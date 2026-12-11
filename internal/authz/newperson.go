package authz

import (
	"context"
	"database/sql"
	"slices"
)

// The default printer group can give a person a role the first time they sign
// in. The role is stored on the org's default row, so it only means something
// while there is a default: choosing another group keeps it, and clearing the
// default drops it. Empty gives none, which is what an existing install keeps.

const (
	// A role that is already set changes nothing, so it does not move the epoch.
	setNewPersonRoleSQL = `UPDATE authz_device_group_default SET new_person_role = ?
		WHERE org_id = ? AND group_id = ? AND new_person_role <> ?`

	selectNewPersonRolesSQL = `SELECT group_id, new_person_role FROM authz_device_group_default
		WHERE new_person_role <> '' ORDER BY group_id`
)

// SetNewPersonRole sets the role a person signing in for the first time gets
// on this group, while it is the default. An empty role gives none. Naming a
// group that is not the default changes nothing, as ClearDefaultDeviceGroup
// does. It takes the admin role on the group's org, as choosing the default
// did: the role reaches every printer that is in the group or joins it later.
func (s *Store) SetNewPersonRole(ctx context.Context, who Subject, id string, role Relation) error {
	if role != "" && !slices.Contains(newPersonRoles, role) {
		return unknownRelation.New("a new person can only be given viewer, operator or manager").
			With(paramType(TypeDeviceGroup), paramRelation(role))
	}

	group, err := NewObject(TypeDeviceGroup, id)
	if err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerGroupOrg(ctx, tx, who, group); refused != nil {
			return 0, refused
		}

		tuples, failed := loadTuples(ctx, tx, s.dialect)
		if failed != nil {
			return 0, failed
		}

		// The setting grants nothing by itself, so no row is recompiled.
		moved.movedNoProjection()

		var changed int64

		for _, org := range indexTuples(tuples).groupOrgs(group.id) {
			written, writeErr := s.rowsAffected(ctx, tx, setNewPersonRoleSQL, "set the new person role",
				string(role), org, group.id, string(role))
			if writeErr != nil {
				return 0, writeErr
			}

			changed += written
		}

		return changed, nil
	})
}

// newPersonRoles are the roles SetNewPersonRole accepts, the ones a group
// grant takes.
var newPersonRoles = []Relation{RelViewer, RelOperator, RelManager}

// GrantNewPerson gives a person who signed in for the first time the role each
// default group is set to give, and answers the grants it wrote. It answers
// none when no default group has a role set.
//
// It is the server acting, not a person, so it takes no caller: the admin who
// set the role decided this. The caller calls it once per person, when the
// person is first recorded, so a grant an admin later withdraws is not written
// again on the next sign-in.
func (s *Store) GrantNewPerson(ctx context.Context, principal string) ([]Tuple, error) {
	subject, err := NewSubject(TypeUser, principal)
	if err != nil {
		return nil, err
	}

	var granted []Tuple

	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		granted = nil

		tuples, readErr := s.newPersonGrants(ctx, tx, subject)
		if readErr != nil {
			return 0, readErr
		}

		for _, tuple := range tuples {
			moved.moved(tuple.object)
		}

		written, writeErr := s.insertTuples(ctx, tx, tuples)
		if writeErr != nil {
			return 0, writeErr
		}

		granted = tuples

		return written, nil
	})
	if err != nil {
		return nil, err
	}

	return granted, nil
}

// newPersonGrants is the grant each default group with a role set gives this
// subject.
func (s *Store) newPersonGrants(ctx context.Context, tx *sql.Tx, subject Subject) ([]Tuple, error) {
	rows, err := tx.QueryContext(ctx, s.q(selectNewPersonRolesSQL))
	if err != nil {
		return nil, storeFailure("read the new person roles", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	var out []Tuple

	for rows.Next() {
		var group, role string
		if err = rows.Scan(&group, &role); err != nil {
			return nil, storeFailure("scan a new person role", err)
		}

		object, objectErr := NewObject(TypeDeviceGroup, group)
		if objectErr != nil {
			return nil, objectErr
		}

		tuple, tupleErr := NewTuple(object, Relation(role), subject)
		if tupleErr != nil {
			return nil, tupleErr
		}

		out = append(out, tuple)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read the new person roles", err)
	}

	return out, nil
}
