package authz

import (
	"context"
	"database/sql"
	"slices"

	"github.com/google/uuid"
)

// A printer group is the object device_group with a name. The graph already
// resolves every grant written on a group down to the printers in it (see
// Resolution in doc.go). This file is the part that was missing: a directory
// that says which groups exist and what a person called each one, and the
// rules for who may change them.
//
// Who administers a group is read off the graph, the way an org's admin is:
//
//   - the admin of the org the group belongs to, which is the org edge written
//     when the group is created
//   - a manager of the group, directly or through a group they are a member
//     of, the way a printer's manager administers that printer's grants
//
// The org admin alone creates, renames and deletes a group. A group's manager
// administers the grants written on it and the printers in it, and only the
// printers they already administer: putting a printer in a group goes through
// the printer's own grant surface as well as the group's.

const (
	insertDeviceGroupSQL = `INSERT INTO authz_device_group (group_id, name, sort_key) VALUES (?, ?, ?)`

	// A rename that leaves the name as it was still changes a row, so the
	// caller is told it worked and the epoch moves once for nothing. A rename is
	// rare enough that the comparison is not worth a second statement.
	renameDeviceGroupSQL = `UPDATE authz_device_group SET name = ?, sort_key = ? WHERE group_id = ?`

	deleteDeviceGroupSQL = `DELETE FROM authz_device_group WHERE group_id = ?`

	// Every tuple naming the group on either side: its org edge, the grants on
	// it, and the printers in it.
	deleteDeviceGroupTuplesSQL = `DELETE FROM authz_tuple
		WHERE (object_type = 'device_group' AND object_id = ?)
		   OR (subject_type = 'device_group' AND subject_id = ?)`

	selectDeviceGroupsSQL = `SELECT group_id, name FROM authz_device_group ORDER BY sort_key, group_id`

	// Which named group each device is directly in. The listing reads it once
	// per page and keeps the rows of the devices it was already allowed to
	// show, so it needs no caller here.
	selectGroupsByDeviceSQL = `SELECT t.object_id, g.group_id, g.name
		FROM authz_tuple t
		JOIN authz_device_group g ON g.group_id = t.subject_id
		WHERE t.object_type = 'device' AND t.relation = 'group' AND t.subject_type = 'device_group'
		ORDER BY t.object_id, g.sort_key, g.group_id`

	selectObservedDevicesSQL = `SELECT device_id FROM device_access
		WHERE subject_type = ? AND subject_id = ? AND (actions & ?) <> 0`
)

// DeviceGroup is one printer group as a caller sees it.
type DeviceGroup struct {
	ID   string
	Name string

	// Devices is the printers in the group the caller may see, in id order. A
	// printer the caller is blocked on stays out, administrator or not: they
	// could not take it out of the group either.
	Devices []string

	// Administer says whether the caller administers the group's roles and
	// printers, so a page offers those controls only to somebody who may use
	// them.
	Administer bool
}

// CreateDeviceGroup makes an empty group in this server's org and returns it.
// Only the org's admin may: a group carries the org's tenancy, and whoever
// creates one decides who administers it.
func (s *Store) CreateDeviceGroup(ctx context.Context, who Subject, name string) (DeviceGroup, error) {
	org, err := NewObject(TypeOrg, bootstrapOrgName)
	if err != nil {
		return DeviceGroup{}, err
	}

	group, err := NewObject(TypeDeviceGroup, uuid.NewString())
	if err != nil {
		return DeviceGroup{}, err
	}

	tenancy, err := NewTuple(group, RelOrg, Subject{typ: TypeOrg, id: org.id})
	if err != nil {
		return DeviceGroup{}, err
	}

	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerObject(ctx, tx, who, org); refused != nil {
			return 0, refused
		}

		moved.moved(group)

		if _, failed := tx.ExecContext(ctx, s.q(insertDeviceGroupSQL), group.id, name, sortKey(name)); failed != nil {
			return 0, storeFailure("insert device group", failed)
		}

		if _, failed := tx.ExecContext(ctx, s.q(insertTupleSQL), tupleArgs(tenancy)...); failed != nil {
			return 0, storeFailure("insert device group org", failed)
		}

		return 1, nil
	})
	if err != nil {
		return DeviceGroup{}, err
	}

	return DeviceGroup{ID: group.id, Name: name, Administer: true}, nil
}

// RenameDeviceGroup changes the name a group is shown by. The id the grants
// are written on stays as it is.
func (s *Store) RenameDeviceGroup(ctx context.Context, who Subject, id, name string) error {
	group, err := NewObject(TypeDeviceGroup, id)
	if err != nil {
		return err
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerGroupOrg(ctx, tx, who, group); refused != nil {
			return 0, refused
		}

		moved.movedNoProjection()

		result, failed := tx.ExecContext(ctx, s.q(renameDeviceGroupSQL), name, sortKey(name), group.id)
		if failed != nil {
			return 0, storeFailure("rename device group", failed)
		}

		renamed, failed := result.RowsAffected()
		if failed != nil {
			return 0, storeFailure("count renamed device groups", failed)
		}

		if renamed == 0 {
			return 0, deniedOnDeviceGroup(group)
		}

		return renamed, nil
	})
}

// DeleteDeviceGroup removes a group with everything written on it: its grants,
// its org edge and the edges that put printers in it. The printers stay. It
// takes access in one change, so nobody is left holding a role on a group
// that has no name.
//
// The org admin who deletes it is bounded the way an org grant is: they may
// not take an action from a principal they do not outrank on any printer the
// group reached. A group grant is inherited standing, which an org admin
// outranks everywhere they are not blocked.
func (s *Store) DeleteDeviceGroup(ctx context.Context, who Subject, id string) error {
	group, err := NewObject(TypeDeviceGroup, id)
	if err != nil {
		return err
	}

	// Nothing is reported on the scope, so the recompile is the whole graph.
	// A group reaches every printer in it, and the walk would visit them all.
	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, _ *scope) (int64, error) {
		if refused := s.mayAdministerGroupOrg(ctx, tx, who, group); refused != nil {
			return 0, refused
		}

		tuples, failed := loadTuples(ctx, tx, s.dialect)
		if failed != nil {
			return 0, failed
		}

		remaining := slices.DeleteFunc(slices.Clone(tuples), func(t Tuple) bool {
			return t.object == group || (t.subject.typ == TypeDeviceGroup && t.subject.id == group.id)
		})

		before, after := indexTuples(tuples), indexTuples(remaining)

		for _, object := range objectsCarryingActions(tuples) {
			if failed = mayRemove(who, object, before.accessOn(object), after.accessOn(object)); failed != nil {
				return 0, failed
			}
		}

		if _, failed = tx.ExecContext(ctx, s.q(deleteDeviceGroupTuplesSQL), group.id, group.id); failed != nil {
			return 0, storeFailure("delete device group tuples", failed)
		}

		// The org edge was there, or the caller would have been refused, so this
		// always changes something. A group written as tuples alone, with no
		// directory row, is deleted the same way.
		if _, failed = tx.ExecContext(ctx, s.q(deleteDeviceGroupSQL), group.id); failed != nil {
			return 0, storeFailure("delete device group", failed)
		}

		return 1, nil
	})
}

// DeviceGroups lists the groups this caller may see, in name order. An
// administrator of a group sees it, an empty group included. Anybody else sees
// a group when they may observe a printer in it. Everybody sees only the
// printers they may observe, so the list says nothing about a printer the graph
// hides from them.
func (s *Store) DeviceGroups(ctx context.Context, who Subject) ([]DeviceGroup, error) {
	mask, err := checkable(ctx, who, ActionObserve)
	if err != nil {
		return nil, err
	}

	tuples, err := loadTuples(ctx, s.db, s.dialect)
	if err != nil {
		return nil, err
	}

	g := indexTuples(tuples)

	observed, err := s.observedDevices(ctx, who, mask)
	if err != nil {
		return nil, err
	}

	members := g.devicesByGroup()

	rows, err := s.db.QueryContext(ctx, s.q(selectDeviceGroupsSQL))
	if err != nil {
		return nil, storeFailure("list device groups", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	out := []DeviceGroup{}

	for rows.Next() {
		var group DeviceGroup
		if err = rows.Scan(&group.ID, &group.Name); err != nil {
			return nil, storeFailure("scan device group", err)
		}

		group.Administer = administersDeviceGroup(g, who, group.ID)

		for _, device := range members[group.ID] {
			if observed[device] {
				group.Devices = append(group.Devices, device)
			}
		}

		if !group.Administer && len(group.Devices) == 0 {
			continue
		}

		slices.Sort(group.Devices)

		out = append(out, group)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("list device groups", err)
	}

	return out, nil
}

// GroupsByDevice is the named groups each device is directly in, by device id,
// with no printers on each group. It answers about every device and decides
// nothing: a caller reads it for the rows a permission check already let
// through. A group nested inside another is not followed, because nothing
// writes a nested group yet.
func (s *Store) GroupsByDevice(ctx context.Context) (map[string][]DeviceGroup, error) {
	rows, err := s.db.QueryContext(ctx, s.q(selectGroupsByDeviceSQL))
	if err != nil {
		return nil, storeFailure("read device groups", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	out := make(map[string][]DeviceGroup)

	for rows.Next() {
		var device string

		var group DeviceGroup
		if err = rows.Scan(&device, &group.ID, &group.Name); err != nil {
			return nil, storeFailure("scan device group", err)
		}

		out[device] = append(out[device], group)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read device groups", err)
	}

	return out, nil
}

// devicesByGroup is every device under each group, the group's own and those of
// the groups inside it.
func (g *graph) devicesByGroup() map[string][]string {
	members := make(map[string][]string)

	for device, groups := range g.deviceGroup {
		for _, group := range groups {
			for _, ancestor := range g.groupChain(group) {
				if !slices.Contains(members[ancestor], device) {
					members[ancestor] = append(members[ancestor], device)
				}
			}
		}
	}

	return members
}

// observedDevices is every device this caller holds the mask on, as a set.
func (s *Store) observedDevices(ctx context.Context, who Subject, mask actionSet) (map[string]bool, error) {
	out := make(map[string]bool)

	if mask == 0 {
		return out, nil
	}

	rows, err := s.db.QueryContext(ctx, s.q(selectObservedDevicesSQL), who.typ.String(), who.id, int64(mask))
	if err != nil {
		return nil, storeFailure("read observed devices", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, storeFailure("scan observed device", err)
		}

		out[id] = true
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read observed devices", err)
	}

	return out, nil
}

// mayAdministerGroupOrg refuses a caller who does not hold admin on an org the
// group belongs to. A group that does not exist has no org, so it is refused
// in the same words as one the caller may not change.
func (s *Store) mayAdministerGroupOrg(ctx context.Context, tx *sql.Tx, who Subject, group Object) error {
	if err := requireAdministering(ctx, group); err != nil {
		return err
	}

	if err := asks(who); err != nil {
		return err
	}

	tuples, err := loadTuples(ctx, tx, s.dialect)
	if err != nil {
		return err
	}

	g := indexTuples(tuples)

	for _, org := range g.groupOrgs(group.id) {
		if administersOrg(g, who, Object{typ: TypeOrg, id: org}) {
			return nil
		}
	}

	return deniedOnDeviceGroup(group)
}

// administersDeviceGroup reports whether this principal administers the
// group: admin of an org above it, or manager of it or of a group above it.
// Both are read off the compiled graph, so a membership change reaches this
// the moment it reaches a permission check.
func administersDeviceGroup(g *graph, who Subject, group string) bool {
	for _, org := range g.groupOrgs(group) {
		if administersOrg(g, who, Object{typ: TypeOrg, id: org}) {
			return true
		}
	}

	target := principal{typ: who.typ, id: who.id}
	held := false

	for _, ancestor := range g.groupChain(group) {
		for _, subject := range g.roles[roleKey{Object: TypeDeviceGroup, ID: ancestor, Relation: RelManager}] {
			g.expand(subject, func(reached principal) {
				if reached == target {
					held = true
				}
			})
		}
	}

	return held
}

// groupOrgs is every org written on the group or on a group above it.
func (g *graph) groupOrgs(group string) []string {
	var out []string

	for _, ancestor := range g.groupChain(group) {
		for _, org := range g.groupOrg[ancestor] {
			if !slices.Contains(out, org) {
				out = append(out, org)
			}
		}
	}

	return out
}

// authorizeOnDeviceGroup decides a mutation of the grants written on a group.
// It is authorizeOnOrg with the group's administrators in place of the org's,
// because a group tuple lands on every printer in the group the way an org
// tuple lands on every printer in the org. Only the role layer is writable
// here: the org edge is written when the group is created and a parent edge
// would nest groups, which nothing shows.
func (s *Store) authorizeOnDeviceGroup(
	ctx context.Context, tx *sql.Tx, who Subject, grant Tuple, kind mutation,
) error {
	if _, isRole := roleLevel(grant.relation); !isRole {
		return accessDenied.New("only a role is written on a device group through this surface: "+
			"its org edge is written when it is created").
			With(paramObject(grant.object), paramRelation(grant.relation))
	}

	return s.authorizeAcross(ctx, tx, who, grant, kind,
		func(g *graph) bool { return administersDeviceGroup(g, who, grant.object.id) },
		deniedOnDeviceGroup)
}

// mayPlace decides putting a printer into a group or taking it out, on top of
// what administering the printer already decided. The caller must administer
// the group as well, because the printer then takes every grant written there.
//
// A printer joins only a group of an org it is already in. The group carries
// its org's tenancy, so a printer of another org joining it would put that
// printer under this org's admins.
func (s *Store) mayPlace(ctx context.Context, tx *sql.Tx, who Subject, grant Tuple, kind mutation) error {
	tuples, err := loadTuples(ctx, tx, s.dialect)
	if err != nil {
		return err
	}

	group := Object{typ: TypeDeviceGroup, id: grant.subject.id}
	before := indexTuples(tuples)

	if !administersDeviceGroup(before, who, group.id) {
		return deniedOnDeviceGroup(group)
	}

	if kind != grantWritten {
		return nil
	}

	held := before.orgsOf(grant.object.id)

	for _, org := range indexTuples(applied(tuples, grant, kind)).orgsOf(grant.object.id) {
		if !slices.Contains(held, org) {
			return accessDenied.New("a device joins a group of an org it is already in").
				With(paramObject(grant.object), paramSubject(grant.subject))
		}
	}

	return nil
}

// deniedOnDeviceGroup refuses a caller who does not administer this group. A
// group that does not exist reaches it by the same path.
func deniedOnDeviceGroup(group Object) error {
	return accessDenied.New("the subject does not administer this device group").With(paramObject(group))
}
