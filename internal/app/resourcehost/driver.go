package resourcehost

import (
	"fmt"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/extension/supervisor"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/sdk/driverwire"
)

// DriverClient is the host's side of one driver module instance. Every
// process the host launches for the instance answers to the same one, and a
// session keeps the process it was opened on (ADR-20261123-sat).
func (h *Host) DriverClient(instance ref.Ref) *driverwire.Client {
	h.mu.Lock()
	defer h.mu.Unlock()

	client, ok := h.drivers[instance]
	if !ok {
		client = driverwire.NewClient()
		h.drivers[instance] = client
	}

	return client
}

// DriverPeer is the session with the running child, and the channel that
// closes when that session ends. A driver module's sessions are opened on it
// and end with it.
func (s *serviceChild) DriverPeer() (driverwire.Peer, <-chan struct{}) {
	conn := s.child.Conn()

	return conn, conn.Done()
}

// DeclarationStamp binds an installed declaration to its exact instance and artefact.
func DeclarationStamp(d resource.Declaration) string {
	return fmt.Sprintf("%s/%v/%d/%s", d.Ref, d.UID, d.Generation, d.Spec.Digest())
}

// DriverDeclaration is captured from the spec used to construct this child.
// Restart bookkeeping cannot change the identity of an already running child.
func (s *serviceChild) DriverDeclaration() string { return s.activation }

// DriverDeclaration reads the serving child, rather than the next declaration.
// A held old process therefore cannot lend authority to a replacement UID.
func (h *Host) DriverDeclaration(instance ref.Ref) (string, bool) {
	runner, ok := h.Instance(instance)
	if !ok {
		return "", false
	}
	if !runner.State().Serving() {
		return "", false
	}
	// The immutable host-owned field needs no RPC or bulkhead admission.
	// Do not call an arbitrary child accessor while projecting Fleet state.
	stamp, serving := supervisor.Peek(runner, func(target any) string {
		child, ok := target.(*serviceChild)
		if !ok {
			return ""
		}
		return child.activation
	})
	return stamp, serving && stamp != "" && runner.State().Serving()
}
