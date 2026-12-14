package simulator

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a simulated printer reports of the filament in each tool, and the load
// and unload it runs, as Buddy firmware 8.0.0 and later does. Only the tree
// shape carries it: the numbered shape is older firmware, which has no
// OpenPrintTag data and keeps its fixed materials here.
//
// The firmware sources, in Prusa-Firmware-Buddy:
//   - src/connect/render.cpp writes material_package_instance in INFO and
//     consumed_weight in telemetry, for every virtual tool: a head with no
//     feeder, or an MMU slot.
//   - src/connect/marlin_printer.cpp reads consumed_weight off
//     src/feature/openprinttag/filament_usage_tracker as the full weight less
//     what is left on the spool.
//   - src/marlin_stubs/pause/M701_2_parse.cpp and M701_2.cpp load and unload.
//     Connect has no load verb: a G frame carries M701 or M702.
//   - src/state/printer_state.cpp reports BUSY while the printer heats for a
//     load and while it moves the filament.

// Spool is the filament loaded in one tool.
type Spool struct {
	// Material is the abbreviation, such as PLA. Empty is nothing loaded.
	Material string
	// Tag is what the printer read off the spool's OpenPrintTag when it was
	// loaded. Nil is a filament picked from the printer's own list.
	Tag *Tag
}

// Tag is what the firmware keeps of an OpenPrintTag and reports to Connect.
// The firmware sends no brand and no material name besides the abbreviation.
type Tag struct {
	// InstanceUUID is the spool's own id, the one Connect matches a spool by.
	InstanceUUID string
	PackageUUID  string
	MaterialUUID string
	// Color is the primary colour as the firmware writes it: #rrggbb, with no
	// alpha, though the key is color_rgba.
	Color string
	// PrintTemp and BedTemp are in degrees. The firmware keeps one
	// temperature, the average of the tag's minimum and maximum, and reports
	// it as both. Zero takes the material's preset.
	PrintTemp int
	BedTemp   int
	// FullWeight is the grams of filament on a full spool, and FullLength its
	// millimetres. The printer tracks usage only when the tag has both.
	FullWeight float64
	FullLength float64
	// NominalWeight says FullWeight is the package's nominal weight and not
	// the weight measured for this spool.
	NominalWeight bool
	// ConsumedWeight is the grams the tag says were used before this load.
	ConsumedWeight float64
}

// tracking reports whether the firmware tracks usage of this spool: it needs
// the full weight and length to turn millimetres into grams.
func (t *Tag) tracking() bool { return t != nil && t.FullWeight > 0 && t.FullLength > 0 }

// Errors of the spool hooks.
var (
	// ErrNoSuchTool is a tool that cannot hold filament: not a head without a
	// feeder and not a slot, or a printer that does not speak the tree shape.
	ErrNoSuchTool = errors.New("the printer has no such tool that holds filament")
	// ErrNoTagReader is a tagged spool on a printer that has no NFC reader for
	// that tool. Only the Core One has one here, and not with an MMU enabled.
	ErrNoTagReader = errors.New("the printer cannot read a tag in this tool")
)

// tagReaderModels are the models built with HAS_ANFC (ProjectOptions.cmake).
//
//nolint:gochecknoglobals // a fixed list, read-only.
var tagReaderModels = []string{"COREONE"}

// preset is a filament the firmware knows by name, with the temperatures it
// reports for it (src/common/filament_presets.cpp).
type preset struct{ nozzle, bed int }

// presets are the firmware's filament types the simulator knows.
//
//nolint:gochecknoglobals // a fixed table, read-only.
var presets = map[string]preset{
	"PLA": {215, 60}, "PETG": {230, 85}, "ASA": {260, 100}, "PC": {275, 100}, "PVB": {215, 75},
	"ABS": {255, 100}, "HIPS": {220, 100}, "PP": {240, 100}, "FLEX": {240, 50}, "PVA": {210, 60},
	"BVOH": {210, 60},
}

// preheatTemp is the preheat temperature of every preset but PC on a printer
// with a load cell.
const preheatTemp = 170

// defaultFilamentDuration is how long a load or an unload takes when the
// config names none. A real one takes a minute or more.
const defaultFilamentDuration = 2 * time.Second

// toolFilament is the filament of one tool: what is loaded, how far the
// tool's odometer has run since the printer started, and where it stood when
// the tagged spool was loaded.
type toolFilament struct {
	spool     Spool
	odometerE float64
	tagBaseE  float64
	// held is the tagged spool on the tool's holder, whose tag the reader
	// sees. An unload leaves it there, so the next load can read it again.
	held *Spool
}

// consumed is the grams the tag's spool has lost, as the firmware reports it:
// the grams on the tag before the load and what the tool fed since, never more
// than the full weight, cut to whole grams. ok is false when nothing is
// tracked, which the firmware reports as null.
func (f *toolFilament) consumed() (int, bool) {
	tag := f.spool.Tag
	if !tag.tracking() {
		return 0, false
	}

	fed := (f.odometerE - f.tagBaseE) * tag.FullWeight / tag.FullLength

	return int(min(tag.FullWeight, tag.ConsumedWeight+fed)), true
}

// filamentOp is a load or an unload the printer is running. It answers the G
// frame that started it with FINISHED once done.
type filamentOp struct {
	id    uint32
	tool  string
	load  *Spool
	start time.Time
	end   time.Time
	// target is the nozzle temperature it heats to.
	target float64
}

// filamentSlot is one tool that holds filament: its tree id, the head it sits
// on, and the material it was built with.
type filamentSlot struct {
	id    string
	head  int
	built string
}

// filamentSlots is every tool that holds filament, in tree order. A printer
// that does not speak the tree shape has none. The caller holds the lock.
func (p *Printer) filamentSlots() []filamentSlot {
	if !p.cfg.ToolTree {
		return nil
	}

	var out []filamentSlot

	for h, head := range p.treeHeads() {
		if p.headDisabled(h) {
			continue
		}

		if len(head.slots) == 0 {
			out = append(out, filamentSlot{id: strconv.Itoa(h), head: h, built: head.tool.material})

			continue
		}

		for s, material := range head.slots {
			out = append(out, filamentSlot{id: strconv.Itoa(h) + "." + strconv.Itoa(s), head: h, built: material})
		}
	}

	return out
}

// filamentOf is the filament of the tool with this id, made from the material
// it was built with on first use. Nil for a tool that holds none. The caller
// holds the lock.
func (p *Printer) filamentOf(id string) *toolFilament {
	if f, ok := p.filament[id]; ok {
		return f
	}

	i := slices.IndexFunc(p.filamentSlots(), func(s filamentSlot) bool { return s.id == id })
	if i < 0 {
		return nil
	}

	if p.filament == nil {
		p.filament = map[string]*toolFilament{}
	}

	f := &toolFilament{spool: Spool{Material: p.filamentSlots()[i].built}}
	p.filament[id] = f

	return f
}

// readsTags reports whether the printer has an NFC reader: a Core One with no
// MMU enabled. The caller holds the lock.
func (p *Printer) readsTags() bool {
	return p.cfg.ToolTree && p.cfg.FeederHeads == 0 && !p.hasMMU() &&
		slices.Contains(tagReaderModels, strings.ToUpper(p.model.Name))
}

// putSpool puts a spool in a tool, as a finished load does. A tagged spool
// starts the usage count from the tool's odometer now. The caller holds the
// lock.
func (p *Printer) putSpool(id string, spool Spool) error {
	f := p.filamentOf(id)
	if f == nil {
		return ErrNoSuchTool
	}

	if spool.Tag != nil && !p.readsTags() {
		return ErrNoTagReader
	}

	// An unload leaves the spool on the holder. Another spool replaces it,
	// and only a tagged one gives the reader a tag to see.
	switch {
	case spool.Tag != nil:
		tag := *spool.Tag
		spool.Tag = &tag
		held := spool
		f.held = &held
	case spool.Material != "":
		f.held = nil
	}

	f.spool = spool
	f.tagBaseE = f.odometerE

	return nil
}

// LoadSpool puts a spool in a tool at once, as a person who loads one at the
// printer does, and volunteers an INFO. A spool with a Tag is one the printer
// read the tag of: the firmware links the tag to the tool on the load. The
// tool is its tree id: "0" for a head with no feeder, "0.2" for a slot.
func (p *Printer) LoadSpool(tool string, spool Spool) error {
	p.mu.Lock()
	err := p.putSpool(tool, spool)
	p.mu.Unlock()

	if err != nil {
		return err
	}

	p.volunteerInfo()

	return nil
}

// UnloadSpool empties a tool at once, as a person who unloads at the printer
// does, and volunteers an INFO. The firmware unlinks the tag on the unload,
// so the tool's consumed_weight turns null.
func (p *Printer) UnloadSpool(tool string) error {
	return p.LoadSpool(tool, Spool{})
}

// Spool is what the tool holds now. ok is false for a tool that holds no
// filament.
func (p *Printer) Spool(tool string) (spool Spool, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.endBusyLocked()

	f := p.filamentOf(tool)
	if f == nil {
		return Spool{}, false
	}

	spool = f.spool
	if spool.Tag != nil {
		tag := *spool.Tag
		spool.Tag = &tag
	}

	return spool, true
}

// treeMaterial is the material_package_instance of one tool, nil for a tool
// with nothing loaded. It has the shape src/connect/render.cpp writes: a class
// on every level, the tag's uuids, colour and full weight when a tag was read,
// and the temperatures of the filament's profile. The caller holds the lock.
func treeMaterial(f *toolFilament) any {
	spool := f.spool
	if spool.Material == "" {
		return nil
	}

	material := map[string]any{"class": "FFF", "abbreviation": spool.Material, "tags": []string{}}
	pack := map[string]any{"class": "FFF", "material": material}
	instance := map[string]any{"class": "FFF", "package": pack}

	temps, known := presets[spool.Material]

	if tag := spool.Tag; tag != nil {
		putText(instance, "uuid", tag.InstanceUUID)
		putText(pack, "uuid", tag.PackageUUID)
		putText(material, "uuid", tag.MaterialUUID)

		if tag.Color != "" {
			material["primary_color"] = map[string]any{"color_rgba": tag.Color}
		}

		if tag.PrintTemp > 0 {
			temps.nozzle, known = tag.PrintTemp, true
		}

		if tag.BedTemp > 0 {
			temps.bed = tag.BedTemp
		}

		// The firmware writes the full weight only while it tracks the spool.
		switch {
		case !tag.tracking():
		case tag.NominalWeight:
			pack["nominal_netto_full_weight"] = int(tag.FullWeight)
		default:
			instance["actual_netto_full_weight"] = int(tag.FullWeight)
		}
	}

	if known {
		material["properties"] = map[string]any{
			"min_print_temperature": temps.nozzle, "max_print_temperature": temps.nozzle,
			"preheat_temperature": preheatTemp,
			"min_bed_temperature": temps.bed, "max_bed_temperature": temps.bed,
		}
	}

	return instance
}

func putText(into map[string]any, key, value string) {
	if value != "" {
		into[key] = value
	}
}

// filamentReadings writes what telemetry says of one tool's filament: the
// odometer and the grams the tagged spool lost, null when nothing is tracked.
// The caller holds the lock.
func filamentReadings(entry map[string]any, f *toolFilament) {
	entry["odometer_id"] = 1
	entry["odometer_e"] = f.odometerE
	entry["consumed_weight"] = nil

	if grams, ok := f.consumed(); ok {
		entry["consumed_weight"] = grams
	}
}

// odometerMMPerPercent is how much filament the simulated print extrudes for
// each percent of progress, in millimetres.
const odometerMMPerPercent = 120.0

// feed runs the odometer of the tool printing now on by the filament a step
// of progress takes. The odometer lives in RAM on the printer, so it counts
// from the start of the session and survives the end of a print. The caller
// holds the lock.
func (p *Printer) feed(from, to int) {
	if to <= from {
		return
	}

	heads := p.treeHeads()
	if len(heads) == 0 || p.headDisabled(0) {
		return
	}

	id := "0"
	if n := len(heads[0].slots); n > 0 {
		id += "." + strconv.Itoa(min(to*n/fullProgress, n-1))
	}

	if f := p.filamentOf(id); f != nil {
		f.odometerE += float64(to-from) * odometerMMPerPercent
	}
}

// startFilament begins the load or unload one G-code line asks for, and
// reports whether it did. Nothing starts on a printer that does not speak the
// tree shape, while a print runs, on a dialog, or for a tool the line
// does not name the way the firmware needs: an MMU loads only the slot P
// names, and M701 with no P does nothing. The caller holds the lock.
//
// S"<name>" names the filament, and the printer loads that type whatever spool
// sits on the holder. With no name it reads the tag of the spool on the holder
// and asks whether to load it, and the simulated person says yes
// (src/marlin_stubs/pause/M70X_preheat.cpp). With no tag, or a name the
// firmware does not know, it asks for the type on its screen, and the
// simulated person picks PLA.
func (p *Printer) startFilament(id uint32, line string) bool {
	word, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	word = strings.ToUpper(word)

	if (word != gcodeLoadFilament && word != gcodeUnloadFilament) || !p.cfg.ToolTree || p.dialog != nil ||
		p.filamentOp != nil || (p.state != stateIdle && p.state != stateReady && p.state != statePaused &&
		p.state != stateFinished && p.state != stateStopped) {
		return false
	}

	tool, ok := p.filamentTarget(word == gcodeLoadFilament, rest)
	if !ok {
		return false
	}

	f := p.filamentOf(tool)
	if f == nil {
		return false
	}

	op := &filamentOp{id: id, tool: tool, start: time.Now()}

	material := f.spool.Material

	if word == gcodeLoadFilament {
		material = filamentNamed(rest)
		op.load = &Spool{Material: material}

		switch _, known := presets[material]; {
		case material == "" && f.held != nil && p.readsTags():
			op.load = f.held
			material = f.held.Material
		case !known:
			material = "PLA"
			op.load.Material = material
		}
	}

	op.target = float64(presets[material].nozzle)
	op.end = op.start.Add(p.filamentDuration())
	p.filamentOp = op

	p.busyResume = p.state
	p.busyUntil = op.end
	p.state = stateBusy

	// A paused print keeps the Printing FSM open, so the firmware reports a
	// load then as PRINTING (get_state in src/state/printer_state.cpp).
	if p.busyResume == statePaused {
		p.state = statePrinting
	}

	return true
}

// filamentTarget is the tool an M701 or M702 names. On a head with a feeder
// the slot is P for a load, which the firmware requires, and T or the slot in
// the nozzle for an unload. Otherwise the head is T, or the first. The caller
// holds the lock.
func (p *Printer) filamentTarget(load bool, parameters string) (string, bool) {
	slot, hasSlot := numberParameter(parameters, 'P')
	head, hasHead := numberParameter(parameters, 'T')

	heads := p.treeHeads()
	if len(heads) > 0 && len(heads[0].slots) > 0 {
		switch {
		case load && !hasSlot:
			return "", false
		case !load:
			slot = p.loadedSlot
			if hasHead {
				slot = head
			}
		}

		return "0." + strconv.Itoa(slot), true
	}

	if !hasHead {
		head = 0
	}

	return strconv.Itoa(head), true
}

// numberParameter reads a whole number a G-code word carries, such as P2.
func numberParameter(parameters string, letter byte) (int, bool) {
	for word := range strings.FieldsSeq(parameters) {
		if len(word) > 1 && (word[0] == letter || word[0] == letter+'a'-'A') {
			if n, err := strconv.Atoi(word[1:]); err == nil && n >= 0 {
				return n, true
			}
		}
	}

	return 0, false
}

// finishFilamentLocked ends the load or unload once its time is up: the tool
// takes the new spool, or none, and the frame that started it is owed a
// FINISHED. The caller holds the lock.
func (p *Printer) finishFilamentLocked() {
	op := p.filamentOp
	if op == nil || time.Now().Before(op.end) {
		return
	}

	spool := Spool{}
	if op.load != nil {
		spool = *op.load
	}

	_ = p.putSpool(op.tool, spool)

	if _, slot, isSlot := strings.Cut(op.tool, "."); isSlot && op.load != nil {
		p.loadedSlot, _ = strconv.Atoi(slot)
	}

	p.filamentOp = nil
	p.filamentDone = append(p.filamentDone, op.id)
}

// takeFilamentDone returns the ids of the frames whose load or unload ended
// since the last call.
func (p *Printer) takeFilamentDone() []uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.endBusyLocked()

	done := p.filamentDone
	p.filamentDone = nil

	return done
}

// filamentRunning reports whether a load or unload holds the printer. The
// firmware refuses every other command meanwhile (Planner::command).
func (p *Printer) filamentRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.endBusyLocked()

	return p.filamentOp != nil
}

// filamentHeat is the nozzle of the head a load or unload runs on: its
// target, and whether it is still heating, which takes the first half. ok is
// false when none runs on that head. The caller holds the lock.
func (p *Printer) filamentHeat(head int) (target float64, heating, ok bool) {
	op := p.filamentOp
	if op == nil {
		return 0, false, false
	}

	if h, _, _ := strings.Cut(op.tool, "."); h != strconv.Itoa(head) {
		return 0, false, false
	}

	return op.target, time.Now().Before(op.start.Add(op.end.Sub(op.start) / heatingShare)), true
}

// heatingShare is the share of a load or unload spent heating: the first half.
const heatingShare = 2

// heatForFilament writes the nozzle of a head a load or unload heats into its
// telemetry entry. The caller holds the lock.
func (p *Printer) heatForFilament(entry map[string]any, head int) {
	if target, heating, ok := p.filamentHeat(head); ok {
		entry["nozzle_target_temp"] = target
		if !heating {
			entry["nozzle_temp"] = target
		}
	}
}

// filamentDuration is how long a load or an unload takes.
func (p *Printer) filamentDuration() time.Duration {
	if p.cfg.FilamentDuration > 0 {
		return p.cfg.FilamentDuration
	}

	return defaultFilamentDuration
}

// beginFilament starts the load or unload the first line of a G frame asks
// for. See startFilament.
func (p *Printer) beginFilament(id uint32, payload []byte) bool {
	line, _, _ := strings.Cut(string(payload), "\n")

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.startFilament(id, line)
}
