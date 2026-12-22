package authz

import (
	"context"
	"database/sql"
	"errors"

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
	object, err := NewObject(TypeDevice, device)
	if err != nil {
		return err
	}

	if node.typ != TypeNode || node.rel != "" {
		return invalidSubject.New("control from above is granted to a node").With(paramSubject(node))
	}

	operator, err := NewTuple(object, RelOperator, node)
	if err != nil {
		return err
	}

	kind, err := NewObject(TypeResourceKind, ref.KindStorage.String())
	if err != nil {
		return err
	}

	storage, err := NewTuple(kind, RelViewer, node)
	if err != nil {
		return err
	}

	if err = requireAdministering(ctx, object); err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		moved.moved(object)
		moved.moved(kind)

		if on {
			return s.nodeControlOn(ctx, tx, who, operator, storage)
		}

		return s.nodeControlOff(ctx, tx, who, operator, storage)
	})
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
