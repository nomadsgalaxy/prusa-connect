package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/app/resourcehost"
	"github.com/prusa3d/prusa-connect/internal/kernel/devicestate"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/printer/capability"
	"github.com/prusa3d/prusa-connect/internal/printer/profile"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/extension"
)

// driverDeclarations is a shared, pull-based lifecycle provider. Existing
// Fleet readers and the vocabulary keep this pointer, not a startup map.
// Resource documents and supervisor status are read through their own locks;
// the cache holds only immutable validated declarations, never live sessions.
// No callback runs under the resource store's lock.
type driverDeclarations struct {
	log        *slog.Logger
	clocks     map[string]*capability.Resolver
	document   func() resource.Document
	status     func(ref.Ref) (httpapi.ResourceStatus, bool)
	activation func(ref.Ref) (string, bool)
	base       devicestate.Installed
	mu         sync.Mutex
	version    string
	cached     bool
	rows       []driverDeclaration
	refused    bool
}

type driverDeclaration struct {
	declaration resource.Declaration
	stamp       string
	states      devicestate.Declaration
	profiles    profile.Registry
	baseline    connectorapi.Set
}

type driverSnapshot struct {
	installed devicestate.Installed
	rows      map[string]driverDeclaration
}

func declarationStamp(d resource.Declaration) string {
	return resourcehost.DeclarationStamp(d)
}

// snapshot refuses all module authority when placement is ambiguous. Static
// declarations are included in collision checks, rather than overwritten.
func (p *driverDeclarations) snapshot() driverSnapshot {
	if p.document == nil || p.status == nil || p.activation == nil {
		return driverSnapshot{installed: p.base, rows: map[string]driverDeclaration{}}
	}
	doc := p.document()
	// Effective host holds can change without a new on-disk document version.
	key := doc.Version
	for _, d := range doc.Instances {
		if d.Ref.Kind() == ref.KindDriver {
			key += "/" + declarationStamp(d)
		}
	}
	p.mu.Lock()
	if !p.cached || p.version != key {
		p.cached = true
		p.version = key
		p.rows = nil
		p.refused = false
		for _, d := range doc.Instances {
			if d.Ref.Kind() != ref.KindDriver || !d.Spec.Enabled || d.Spec.Module == nil || d.Spec.Module.Driver == nil {
				continue
			}
			block := d.Spec.Module.Driver
			baseline, err := driverOf(block.Dialect, block.Baseline)
			if err != nil {
				p.refused = true
				continue
			}
			profiles, err := moduleProfiles(block.Profiles)
			if err != nil {
				p.refused = true
				continue
			}
			var dialect connectorapi.Dialect
			if err = json.Unmarshal(block.Dialect, &dialect); err != nil {
				p.refused = true
				continue
			}
			namespace, ok := d.ModuleNamespace()
			if !ok {
				p.refused = true
				continue
			}
			p.rows = append(p.rows, driverDeclaration{declaration: d, stamp: declarationStamp(d), baseline: baseline.Clone(), profiles: profiles,
				states: devicestate.Declaration{Namespace: extension.Namespace(namespace), Kind: ref.KindPrinter, Connector: connectorapi.TypeName(d.Spec.Type), Instances: []string{d.Ref.ID()}, States: dialect.States.Clone()}})
		}
	}
	// Published rows are immutable and replaced wholesale. Host callbacks must
	// not own the cache lock, including when one driver is stopping.
	rows, refused := p.rows, p.refused
	p.mu.Unlock()
	out := driverSnapshot{installed: p.base, rows: map[string]driverDeclaration{}}
	if refused {
		return out
	}
	declarations := p.base.Declarations()
	instances := map[string]bool{}
	for _, d := range declarations {
		for _, instance := range d.Instances {
			instances[instance] = true
		}
	}
	for _, row := range rows {
		status, ok := p.status(row.declaration.Ref)
		if !ok || !status.Serving || status.ObservedGeneration != row.declaration.Generation {
			continue
		}
		activation, serving := p.activation(row.declaration.Ref)
		if !serving || activation != row.stamp {
			continue
		}
		name := row.declaration.Ref.ID()
		if instances[name] {
			return driverSnapshot{rows: map[string]driverDeclaration{}}
		}
		instances[name] = true
		out.rows[name] = row
		if len(row.states.States.States) == 0 {
			continue
		}
		// Instances of one type may share exactly the same declaration. A second
		// different state set is a collision, never a last-writer-wins update.
		merged := false
		for i, d := range declarations {
			if d.Kind == row.states.Kind && d.Connector == row.states.Connector {
				left, _ := json.Marshal(d.States)
				right, _ := json.Marshal(row.states.States)
				if string(left) != string(right) || d.Namespace != row.states.Namespace {
					return driverSnapshot{rows: map[string]driverDeclaration{}}
				}
				declarations[i].Instances = append(declarations[i].Instances, name)
				merged = true
				break
			}
		}
		if !merged {
			declarations = append(declarations, row.states)
		}
		out.rows[name] = row
	}
	placed, err := devicestate.Place(declarations...)
	if err != nil {
		return driverSnapshot{rows: map[string]driverDeclaration{}}
	}
	out.installed = placed
	return out
}

func (p *driverDeclarations) Declarations() []devicestate.Declaration {
	return p.snapshot().installed.Declarations()
}

func (p *driverDeclarations) current(name, stamp string) bool {
	row, ok := p.snapshot().rows[name]
	return ok && stamp != "" && row.stamp == stamp
}

func (p *driverDeclarations) stateFor(device httpapi.Device) (connectorapi.StateSet, bool) {
	snapshot := p.snapshot()
	stamp := device.DriverActivation
	if row, ok := snapshot.rows[device.Driver]; ok {
		if stamp != row.stamp {
			return connectorapi.StateSet{}, false
		}
	} else if stamp != "" {
		return connectorapi.StateSet{}, false
	}
	// A missing module declaration must never fall through to a similarly
	// named static declaration; placement above refuses such a collision.
	states := statesByInstance(snapshot.installed)
	state, ok := states[device.Driver]
	return state, ok
}

// binding supplies a validated declaration before its process is serving, so
// an endpoint can wait for initial installation without a second lifecycle
// watcher. Connect still requires the current serving generation.
type driverBinding struct {
	stamp    string
	baseline connectorapi.Set
	resolver *capability.Resolver
}

func (p *driverDeclarations) binding(name string) (driverBinding, bool) {
	_ = p.snapshot()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refused {
		return driverBinding{}, false
	}
	for _, row := range p.rows {
		if row.declaration.Ref.ID() == name {
			if p.clocks == nil {
				p.clocks = map[string]*capability.Resolver{}
			}
			clock := p.clocks[name]
			if clock == nil {
				log := p.log
				if log == nil {
					log = slog.New(slog.DiscardHandler)
				}
				clock = capability.NewResolver(profile.Registry{}, log)
				p.clocks[name] = clock
			}
			return driverBinding{stamp: row.stamp, baseline: row.baseline.Clone(), resolver: clock.WithProfiles(row.profiles)}, true
		}
	}
	return driverBinding{}, false
}

// checkDeclaration prevents a new SDK transfer or print from borrowing a held
// old session. Existing transfer/history reads are intentionally untouched.
func (f moduleFleet) checkDeclaration(ctx context.Context, who, id string) error {
	if f.declarations == nil {
		return nil
	}
	device, err := f.fleet.Get(ctx, who, id)
	if err != nil {
		return moduleRefusal(err)
	}
	stamp := device.DriverActivation
	if stamp != "" {
		if f.declarations.current(device.Driver, stamp) {
			return nil
		}
		return fmt.Errorf("%w: installed driver declaration is not current", deviceapi.ErrDenied)
	}
	if _, module := f.declarations.binding(device.Driver); module {
		return fmt.Errorf("%w: driver activation has no declaration", deviceapi.ErrDenied)
	}
	return nil
}
