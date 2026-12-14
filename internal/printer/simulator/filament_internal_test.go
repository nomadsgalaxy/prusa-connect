package simulator

import (
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// demoTag is a 1 kg spool of 330 m that has lost 100 g before it was loaded.
func demoTag() *Tag {
	return &Tag{
		InstanceUUID: "5a7d3c1e-0000-4000-8000-000000000001",
		PackageUUID:  "5a7d3c1e-0000-4000-8000-000000000002",
		MaterialUUID: "5a7d3c1e-0000-4000-8000-000000000003",
		Color:        "#ff8000", PrintTemp: 220, BedTemp: 65,
		FullWeight: 1000, FullLength: 330000, ConsumedWeight: 100,
	}
}

func newTreePrinter(t *testing.T, model string, mmu bool) *Printer {
	t.Helper()

	p, err := New(Config{Model: model, BaseURL: "http://127.0.0.1:1", ToolTree: true, MMU: mmu})
	if err != nil {
		t.Fatalf("new %s: %v", model, err)
	}

	return p
}

// treeTool is one tool of INFO's tools object, or of a telemetry frame's.
func treeTool(t *testing.T, tools any, id string) map[string]any {
	t.Helper()

	tool, ok := tools.(map[string]any)[id].(map[string]any)
	if !ok {
		t.Fatalf("no tool %s in %v", id, tools)
	}

	return tool
}

func (p *Printer) infoTool(t *testing.T, id string) map[string]any {
	t.Helper()

	return treeTool(t, p.infoData()["tools"], id)
}

// headTool is head 0 in a telemetry frame.
func (p *Printer) headTool(t *testing.T) map[string]any {
	t.Helper()

	p.mu.Lock()
	defer p.mu.Unlock()

	return treeTool(t, p.telemetryFields()["tools"], "0")
}

// A tagged spool reaches INFO in the shape src/connect/render.cpp writes it:
// a class on every level, the three uuids, the colour as #rrggbb, the actual
// full weight on the instance, and one temperature as both ends of a range.
func TestATaggedSpoolReachesINFOAsTheFirmwareWritesIt(t *testing.T) {
	t.Parallel()

	p := newTreePrinter(t, "COREONE", false)
	if err := p.LoadSpool("0", Spool{Material: "PETG", Tag: demoTag()}); err != nil {
		t.Fatalf("load: %v", err)
	}

	got, err := json.Marshal(p.infoTool(t, "0")["material_package_instance"])
	if err != nil {
		t.Fatal(err)
	}

	const want = `{"actual_netto_full_weight":1000,"class":"FFF","package":{"class":"FFF",` +
		`"material":{"abbreviation":"PETG","class":"FFF","primary_color":{"color_rgba":"#ff8000"},` +
		`"properties":{"max_bed_temperature":65,"max_print_temperature":220,"min_bed_temperature":65,` +
		`"min_print_temperature":220,"preheat_temperature":170},"tags":[],` +
		`"uuid":"5a7d3c1e-0000-4000-8000-000000000003"},"uuid":"5a7d3c1e-0000-4000-8000-000000000002"},` +
		`"uuid":"5a7d3c1e-0000-4000-8000-000000000001"}`

	if string(got) != want {
		t.Errorf("material_package_instance\n got %s\nwant %s", got, want)
	}

	// A nominal weight is the package's, and a tag with no length is not
	// tracked, so it carries no weight at all.
	nominal := demoTag()
	nominal.NominalWeight = true

	if err = p.LoadSpool("0", Spool{Material: "PLA", Tag: nominal}); err != nil {
		t.Fatal(err)
	}

	instance, _ := p.infoTool(t, "0")["material_package_instance"].(map[string]any)
	pack, _ := instance["package"].(map[string]any)

	if pack["nominal_netto_full_weight"] != 1000 || instance["actual_netto_full_weight"] != nil {
		t.Errorf("a nominal weight sits on the instance %v and the package %v", instance, pack)
	}
}

// consumed_weight is the tag's grams before the load and what the tool fed
// since. It stays after the print, as the odometer does, and turns null once
// the spool is unloaded.
func TestTheConsumedWeightGrowsWithThePrintAndStaysAfterIt(t *testing.T) {
	t.Parallel()

	p := newTreePrinter(t, "COREONE", false)
	if err := p.LoadSpool("0", Spool{Material: "PLA", Tag: demoTag()}); err != nil {
		t.Fatalf("load: %v", err)
	}

	if got := p.headTool(t)["consumed_weight"]; got != 100 {
		t.Fatalf("before the print consumed_weight is %v, want the tag's 100", got)
	}

	p.state = statePrinting
	p.job = job{id: 1, path: "/usb/a.bgcode", frames: 10}

	for range 10 {
		p.advance()
	}

	// 100 percent at 120 mm a percent is 12 m, and 12 m of 330 m of 1 kg is
	// 36.36 g.
	tool := p.headTool(t)
	if tool["consumed_weight"] != 136 || tool["odometer_e"] != 12000.0 {
		t.Errorf("after the print consumed_weight is %v and odometer_e %v, want 136 and 12000",
			tool["consumed_weight"], tool["odometer_e"])
	}

	p.state = stateIdle
	if got := p.headTool(t)["consumed_weight"]; got != 136 {
		t.Errorf("once the printer is idle consumed_weight is %v, want 136", got)
	}

	if err := p.UnloadSpool("0"); err != nil {
		t.Fatal(err)
	}

	if got, present := p.headTool(t)["consumed_weight"]; !present || got != nil {
		t.Errorf("an empty tool reports consumed_weight %v, want null", got)
	}

	if got := p.infoTool(t, "0")["material_package_instance"]; got != nil {
		t.Errorf("an empty tool reports a material %v", got)
	}
}

func TestOnlyAPrinterWithAReaderTakesATag(t *testing.T) {
	t.Parallel()

	tagged := Spool{Material: "PLA", Tag: demoTag()}

	cases := map[string]struct {
		model string
		mmu   bool
		tree  bool
		tool  string
		spool Spool
		want  error
	}{
		"a Core One": {model: "COREONE", tree: true, tool: "0", spool: tagged},
		"an MK4S":    {model: "MK4S", tree: true, tool: "0", spool: tagged, want: ErrNoTagReader},
		"a Core One with an MMU": {
			model: "COREONE", mmu: true, tree: true, tool: "0.1", spool: tagged, want: ErrNoTagReader,
		},
		"a plain spool":      {model: "MK4S", tree: true, tool: "0", spool: Spool{Material: "PETG"}},
		"no such tool":       {model: "COREONE", tree: true, tool: "1", spool: tagged, want: ErrNoSuchTool},
		"the numbered shape": {model: "COREONE", tool: "0", spool: tagged, want: ErrNoSuchTool},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, err := New(Config{Model: tc.model, BaseURL: "http://127.0.0.1:1", ToolTree: tc.tree, MMU: tc.mmu})
			if err != nil {
				t.Fatal(err)
			}

			if err = p.LoadSpool(tc.tool, tc.spool); !errors.Is(err, tc.want) {
				t.Errorf("LoadSpool = %v, want %v", err, tc.want)
			}
		})
	}
}

// M701 heats the nozzle for the first half of the load and moves the
// filament for the second, BUSY throughout, and names the frame in telemetry.
func TestM701HeatsThenLoadsTheNamedFilament(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := newTreePrinter(t, "COREONE", false)
		p.cfg.FilamentDuration = 2 * time.Second

		if !p.beginFilament(7, []byte(`M701 S"PETG" W2`)) {
			t.Fatal("M701 started nothing")
		}

		p.mu.Lock()
		frame := p.telemetryFields()
		p.mu.Unlock()

		if frame["state"] != stateBusy || frame["target_nozzle"] != 230.0 || frame["temp_nozzle"] != ambientTemp ||
			frame["command_id"] != uint32(7) {
			t.Errorf("while heating the frame is %v", frame)
		}

		time.Sleep(time.Second)

		if got := p.headTool(t)["nozzle_temp"]; got != 230.0 {
			t.Errorf("while loading the nozzle is at %v, want 230", got)
		}

		if !p.filamentRunning() {
			t.Error("the load ended halfway")
		}

		time.Sleep(time.Second)

		if done := p.takeFilamentDone(); len(done) != 1 || done[0] != 7 {
			t.Errorf("the frames owed a FINISHED are %v, want [7]", done)
		}

		if spool, _ := p.Spool("0"); spool.Material != "PETG" || p.State() != stateIdle {
			t.Errorf("after the load the tool holds %+v and the printer is %s", spool, p.State())
		}

		if !p.beginFilament(8, []byte("M702 W2")) {
			t.Fatal("M702 started nothing")
		}

		time.Sleep(2 * time.Second)

		if spool, _ := p.Spool("0"); spool.Material != "" {
			t.Errorf("after the unload the tool holds %+v", spool)
		}
	})
}

// The firmware loads an MMU slot only when P names it, and starts no load
// while a print runs.
func TestM701StartsOnlyWhereTheFirmwareLoads(t *testing.T) {
	t.Parallel()

	mmu := newTreePrinter(t, "MK4S", true)
	if mmu.beginFilament(1, []byte(`M701 S"PETG" W2`)) {
		t.Error("M701 with no P loaded a slot")
	}

	if !mmu.beginFilament(2, []byte(`M701 P2 S"PETG" W2`)) || mmu.filamentOp.tool != "0.2" {
		t.Errorf("M701 P2 started %+v, want a load of slot 0.2", mmu.filamentOp)
	}

	printing := newTreePrinter(t, "COREONE", false)
	printing.state = statePrinting

	if printing.beginFilament(1, []byte(`M701 S"PETG"`)) {
		t.Error("M701 started a load during a print")
	}

	numbered, err := New(Config{Model: "COREONE", BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}

	if numbered.beginFilament(1, []byte(`M701 S"PETG"`)) {
		t.Error("M701 started a load on a printer of the numbered shape")
	}
}

// A paused print keeps the firmware's Printing FSM open, so an M701 sent then
// runs and the printer reports PRINTING until the load ends, and PAUSED again
// after (get_state in src/state/printer_state.cpp). The print does not move on
// meanwhile.
func TestM701LoadsOnAPausedPrinterAndKeepsThePrint(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := newTreePrinter(t, "COREONE", false)
		p.cfg.FilamentDuration = 2 * time.Second
		p.state = statePaused
		p.job = job{id: 1, path: "/usb/a.bgcode", frames: 10, printed: 3}

		if !p.beginFilament(7, []byte(`M701 S"PETG" W2`)) {
			t.Fatal("M701 started nothing on a paused printer")
		}

		if p.advance(); p.State() != statePrinting || p.job.printed != 3 {
			t.Errorf("while loading the printer is %s at frame %d, want PRINTING at 3", p.State(), p.job.printed)
		}

		time.Sleep(2 * time.Second)

		if done := p.takeFilamentDone(); len(done) != 1 || done[0] != 7 {
			t.Errorf("the frames owed a FINISHED are %v, want [7]", done)
		}

		if spool, _ := p.Spool("0"); spool.Material != "PETG" || p.State() != statePaused || p.job.printed != 3 {
			t.Errorf("after the load the tool holds %+v and the printer is %s at frame %d",
				spool, p.State(), p.job.printed)
		}
	})
}

// On an MMU, M702 unloads the slot T names, else the slot in the nozzle,
// which is slot 0 before any load. Another head's load
// still names its G frame in telemetry.
func TestM702UnloadsTheSlotTNames(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]string{"M702 T3 W2": "0.3", "M702 W2": "0.0"} {
		p := newTreePrinter(t, "MK4S", true)
		if !p.beginFilament(5, []byte(line)) || p.filamentOp.tool != want {
			t.Errorf("%s started %+v, want an unload of slot %s", line, p.filamentOp, want)
		}

		p.mu.Lock()
		id := p.telemetryFields()["command_id"]
		p.mu.Unlock()

		if id != uint32(5) {
			t.Errorf("while %s runs command_id is %v, want 5", line, id)
		}
	}
}

// On an MMU, M702 with no T unloads the slot the last load reached, whose
// filament is in the nozzle, and an idle printer reports that slot active.
func TestM702UnloadsTheSlotTheLastLoadReached(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := newTreePrinter(t, "MK4S", true)
		p.cfg.FilamentDuration = time.Second

		if !p.beginFilament(1, []byte(`M701 P3 S"PETG" W2`)) {
			t.Fatal("M701 P3 started nothing")
		}

		time.Sleep(2 * time.Second)
		p.takeFilamentDone()

		p.mu.Lock()
		active := treeTool(t, p.telemetryFields()["tools"], "0.3")["active"]
		p.mu.Unlock()

		if active != true {
			t.Errorf("after a load of slot 3 the idle printer reports it active=%v", active)
		}

		if !p.beginFilament(2, []byte("M702 W2")) || p.filamentOp.tool != "0.3" {
			t.Errorf("M702 started %+v, want an unload of slot 0.3", p.filamentOp)
		}
	})
}

// A spool with no tag that goes on the holder replaces the tagged one, so a
// later load with no name finds no tag to read.
func TestAnUntaggedSpoolTakesTheTaggedOnesPlace(t *testing.T) {
	t.Parallel()

	p := newTreePrinter(t, "COREONE", false)
	if err := p.LoadSpool("0", Spool{Material: "PLA", Tag: demoTag()}); err != nil {
		t.Fatal(err)
	}

	if err := p.LoadSpool("0", Spool{Material: "ASA"}); err != nil {
		t.Fatal(err)
	}

	if err := p.UnloadSpool("0"); err != nil {
		t.Fatal(err)
	}

	if held := p.filamentOf("0").held; held != nil {
		t.Errorf("the holder still holds %+v after an untagged spool replaced it", held)
	}
}

// During a print on an MMU, the odometer that moves is the slot the progress
// has reached: at half of five slots, slot 2.
func TestAPrintOnAnMMUFeedsTheSlotItHasReached(t *testing.T) {
	t.Parallel()

	p := newTreePrinter(t, "MK4S", true)
	p.feed(40, 50)

	for _, id := range []string{"0.0", "0.1", "0.2", "0.3", "0.4"} {
		want := 0.0
		if id == "0.2" {
			want = 10 * odometerMMPerPercent
		}

		if got := p.filamentOf(id).odometerE; got != want {
			t.Errorf("slot %s fed %v mm, want %v", id, got, want)
		}
	}
}

// A spool read back is a copy: changing its tag does not change the printer.
func TestSpoolReturnsACopyOfTheTag(t *testing.T) {
	t.Parallel()

	p := newTreePrinter(t, "COREONE", false)
	if err := p.LoadSpool("0", Spool{Material: "PLA", Tag: demoTag()}); err != nil {
		t.Fatal(err)
	}

	spool, _ := p.Spool("0")
	spool.Tag.ConsumedWeight = 900

	if again, _ := p.Spool("0"); again.Tag.ConsumedWeight != 100 {
		t.Errorf("the printer's tag now has %v g used, want 100", again.Tag.ConsumedWeight)
	}
}
