package authz

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// heldOperatorGrantSQL finds any device a node principal holds operator on
// through a grant written for it, on the device or on a device group a device
// is in, across the whole graph and not only what the caller administers.
//
// shortcut: it reads no group above the device's own, extend it when a surface
// writes device_group#parent.
const heldOperatorGrantSQL = `SELECT 1 FROM authz_tuple held
	WHERE held.subject_type = ? AND held.subject_id = ? AND held.subject_relation = ''
	  AND ((held.object_type = 'device' AND held.relation = 'operator')
	    OR (held.object_type = 'device_group' AND held.relation IN ('operator', 'manager')
	      AND EXISTS (SELECT 1 FROM authz_tuple placed
	        WHERE placed.object_type = 'device' AND placed.relation = 'group'
	          AND placed.subject_type = 'device_group' AND placed.subject_id = held.object_id)))
	LIMIT 1`

// SetNodeControl lets the server above, named by a node principal, control one
// printer, or stops it, in one transaction. On writes operator on the
// printer and viewer on the storage resource kind, which a print sent from
// above reads its file through. Off withdraws the operator, and the storage
// viewer only once the node holds operator on no printer at all.
//
// The caller must administer the printer, and both grants are decided as
// WriteGrant and WithdrawGrant decide them, so a caller who may not confer
// the storage grant may not turn the switch on. The storage grant follows
// from the printer grants, so whether any printer still needs it is decided
// from every printer of the graph and never from what the caller can see.
//
// Off withdraws the storage grant only when the caller may withdraw it, so a
// storage grant written directly by someone the caller does not outrank stays.
// A caller refused the storage grant still turns the switch off.
func (s *Store) SetNodeControl(ctx context.Context, who Subject, device string, node Subject, on bool) error {
	operator, storage, err := nodeControlGrants(device, node)
	if err != nil {
		return err
	}

	if err = requireAdministering(ctx, operator.object); err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		moved.moved(operator.object)
		moved.moved(storage.object)

		if on {
			return s.nodeControlOn(ctx, tx, who, operator, storage)
		}

		return s.nodeControlOff(ctx, tx, who, operator, storage)
	})
}

// GrantNodeControl writes what SetNodeControl writes with on. It takes no
// caller: the host calls it for a choice about the server above that was
// checked when a person made it (ADR-20261222-34r rule 25), and that person can
// have lost their role since. A device the directory does not hold is refused.
func (s *Store) GrantNodeControl(ctx context.Context, device string, node Subject) error {
	operator, storage, err := nodeControlGrants(device, node)
	if err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		moved.moved(operator.object)
		moved.moved(storage.object)

		if _, unknown := s.kindOfDevice(ctx, tx, device); unknown != nil {
			return 0, unknown
		}

		return s.execTuples(ctx, tx, insertTupleSQL, operator, storage)
	})
}

// WithdrawNodeControl deletes what GrantNodeControl writes, whoever wrote it.
// It takes no caller for the same reason. The storage viewer goes with the last
// operator the node holds, and a grant that is not there is no error.
func (s *Store) WithdrawNodeControl(ctx context.Context, device string, node Subject) error {
	operator, storage, err := nodeControlGrants(device, node)
	if err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		moved.moved(operator.object)
		moved.moved(storage.object)

		changed, failed := s.execTuples(ctx, tx, deleteTupleSQL, operator)
		if failed != nil {
			return 0, failed
		}

		held, failed := s.holdsOperatorGrant(ctx, tx, node)
		if failed != nil || held {
			return changed, failed
		}

		removed, failed := s.execTuples(ctx, tx, deleteTupleSQL, storage)

		return changed + removed, failed
	})
}

// NodeControlled returns every device a node principal holds operator on
// through a grant written for it, in id order. It is a raw read like Tuples:
// the caller that withdraws the grants has to know all of them.
func (s *Store) NodeControlled(ctx context.Context, node Subject) ([]string, error) {
	tuples, err := s.Tuples(ctx)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, tuple := range tuples {
		if tuple.object.typ == TypeDevice && tuple.relation == RelOperator && tuple.subject == node {
			out = append(out, tuple.object.id)
		}
	}

	slices.Sort(out)

	return out, nil
}

// nodeControlGrants are the two grants that let a node control one device.
func nodeControlGrants(device string, node Subject) (operator, storage Tuple, err error) {
	object, err := NewObject(TypeDevice, device)
	if err != nil {
		return operator, storage, err
	}

	if node.typ != TypeNode || node.rel != "" {
		return operator, storage, invalidSubject.New("control from above is granted to a node").
			With(paramSubject(node))
	}

	if operator, err = NewTuple(object, RelOperator, node); err != nil {
		return operator, storage, err
	}

	kind, err := NewObject(TypeResourceKind, ref.KindStorage.String())
	if err != nil {
		return operator, storage, err
	}

	storage, err = NewTuple(kind, RelViewer, node)

	return operator, storage, err
}

func (s *Store) nodeControlOn(ctx context.Context, tx *sql.Tx, who Subject, operator, storage Tuple) (int64, error) {
	for _, grant := range []Tuple{operator, storage} {
		if refused := s.authorize(ctx, tx, who, grant, grantWritten); refused != nil {
			return 0, refused
		}
	}

	return s.execTuples(ctx, tx, insertTupleSQL, operator, storage)
}

func (s *Store) nodeControlOff(ctx context.Context, tx *sql.Tx, who Subject, operator, storage Tuple) (int64, error) {
	if refused := s.authorize(ctx, tx, who, operator, grantWithdrawn); refused != nil {
		return 0, refused
	}

	changed, err := s.execTuples(ctx, tx, deleteTupleSQL, operator)
	if err != nil {
		return 0, err
	}

	held, err := s.holdsOperatorGrant(ctx, tx, storage.subject)
	if err != nil || held {
		return changed, err
	}

	if refused := s.authorize(ctx, tx, who, storage, grantWithdrawn); refused != nil {
		if fault.HasCode(refused, accessDenied.Code()) {
			return changed, nil
		}

		return 0, refused
	}

	removed, err := s.execTuples(ctx, tx, deleteTupleSQL, storage)
	if err != nil {
		return 0, err
	}

	return changed + removed, nil
}

// execTuples runs one insert or delete for each tuple and counts the rows it
// changed.
func (s *Store) execTuples(ctx context.Context, tx *sql.Tx, query string, tuples ...Tuple) (int64, error) {
	var changed int64

	for _, tuple := range tuples {
		result, err := tx.ExecContext(ctx, s.q(query), tupleArgs(tuple)...)
		if err != nil {
			return 0, storeFailure("write a node control grant", err)
		}

		rows, err := result.RowsAffected()
		if err != nil {
			return 0, storeFailure("count node control grants", err)
		}

		changed += rows
	}

	return changed, nil
}

// holdsOperatorGrant reports whether a grant, on a printer or on its group,
// gives the node operator on any printer.
func (s *Store) holdsOperatorGrant(ctx context.Context, tx *sql.Tx, node Subject) (bool, error) {
	var one int

	err := tx.QueryRowContext(ctx, s.q(heldOperatorGrantSQL), node.typ.String(), node.id).Scan(&one)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	default:
		return false, storeFailure("read the operator grants of a node", err)
	}
}
