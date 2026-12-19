package authz

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// A sign-in group rule turns a group the identity provider says a person is in
// into a role here: a role on a printer group, or admin on the org. The
// provider's groups arrive with every sign-in, and SyncSignInGroups makes the
// person's rule-made roles match them.
//
// Three tables hold it. authz_idp_rule is the rules an admin wrote.
// authz_idp_review is each person's standing on a rule that waits for an
// admin: pending, approved or rejected. authz_idp_grant is every tuple a rule
// wrote, so a sync takes back only what a rule gave. A role an admin gave by
// hand is never in it, and an admin who writes a role a rule already gave
// takes it over, so a sync leaves it alone from then on.

const (
	insertIDPRuleSQL = `INSERT INTO authz_idp_rule (rule_id, idp_group, group_id, role, auto)
		VALUES (?, ?, ?, ?, ?)`

	selectIDPRulesSQL = `SELECT rule_id, idp_group, group_id, role, auto FROM authz_idp_rule`

	setIDPRuleAutoSQL = `UPDATE authz_idp_rule SET auto = ? WHERE rule_id = ? AND auto <> ?`

	deleteIDPRuleSQL = `DELETE FROM authz_idp_rule WHERE rule_id = ?`

	deleteIDPRulesOnGroupSQL = `DELETE FROM authz_idp_rule WHERE group_id = ?`

	selectIDPReviewsSQL = `SELECT principal, rule_id, state FROM authz_idp_review`

	selectIDPReviewsOfSQL = `SELECT rule_id, state FROM authz_idp_review WHERE principal = ?`

	insertIDPReviewSQL = `INSERT INTO authz_idp_review (principal, rule_id, state) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`

	setIDPReviewSQL = `UPDATE authz_idp_review SET state = ? WHERE principal = ? AND rule_id = ? AND state <> ?`

	deleteIDPReviewSQL = `DELETE FROM authz_idp_review WHERE principal = ? AND rule_id = ?`

	deleteIDPReviewsOfRuleSQL = `DELETE FROM authz_idp_review WHERE rule_id = ?`

	selectIDPGrantsOfSQL = `SELECT object_type, object_id, relation FROM authz_idp_grant WHERE subject_id = ?`

	selectIDPGrantsOnSQL = `SELECT subject_id FROM authz_idp_grant
		WHERE object_type = ? AND object_id = ? AND relation = ?`

	insertIDPGrantSQL = `INSERT INTO authz_idp_grant (object_type, object_id, relation, subject_id)
		VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`

	deleteIDPGrantSQL = `DELETE FROM authz_idp_grant
		WHERE object_type = ? AND object_id = ? AND relation = ? AND subject_id = ?`

	deleteIDPGrantsOnGroupSQL = `DELETE FROM authz_idp_grant WHERE object_type = 'device_group' AND object_id = ?`

	selectTupleExistsSQL = `SELECT COUNT(*) FROM authz_tuple
		WHERE object_type = ? AND object_id = ? AND relation = ?
		  AND subject_type = ? AND subject_id = ? AND subject_relation = ?`
)

// The states a person's match on a rule that waits for review takes.
const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewRejected = "rejected"
)

// SignInRule is one rule: people in IDPGroup get Role on the printer group
// DeviceGroup, or admin on the org when Role is admin. An empty IDPGroup is
// the catch-all: it matches a person no other rule matches. Auto applies a
// match at once; otherwise an admin approves each person first.
type SignInRule struct {
	ID          string
	IDPGroup    string
	DeviceGroup string
	Role        Relation
	Auto        bool
}

// SignInReview is one person's standing on a rule an admin reviews.
type SignInReview struct {
	Principal string
	RuleID    string
	State     string
}

// SignInSync is what one sign-in changed, for a log line.
type SignInSync struct {
	Added   []Tuple
	Removed []Tuple
	Pending []string
}

// signInRoles are the roles a rule gives. admin is on the org; the rest are on
// a printer group.
var signInRoles = []Relation{RelViewer, RelOperator, RelManager, RelAdmin}

// MatchSignInRules is the rules a person in these provider groups matches.
// Names compare without case, because a directory such as LDAP does. The
// catch-all rules match only when nothing else does.
func MatchSignInRules(rules []SignInRule, groups []string) []SignInRule {
	var matched, fallback []SignInRule

	for _, rule := range rules {
		if rule.IDPGroup == "" {
			fallback = append(fallback, rule)

			continue
		}

		if slices.ContainsFunc(groups, func(g string) bool { return strings.EqualFold(g, rule.IDPGroup) }) {
			matched = append(matched, rule)
		}
	}

	if len(matched) == 0 {
		return fallback
	}

	return matched
}

// tupleFor is the grant a rule gives this person.
func (r SignInRule) tupleFor(subject Subject) (Tuple, error) {
	if r.Role == RelAdmin {
		return NewTuple(Object{typ: TypeOrg, id: bootstrapOrgName}, RelAdmin, subject)
	}

	group, err := NewObject(TypeDeviceGroup, r.DeviceGroup)
	if err != nil {
		return Tuple{}, err
	}

	return NewTuple(group, r.Role, subject)
}

// SignInRules is every rule and every review, for the org admin. Rules come
// in provider group order, the catch-all last; reviews by person.
func (s *Store) SignInRules(ctx context.Context, who Subject) ([]SignInRule, []SignInReview, error) {
	if err := s.mayAdministerObject(ctx, s.db, who, Object{typ: TypeOrg, id: bootstrapOrgName}); err != nil {
		return nil, nil, err
	}

	rules, err := s.signInRules(ctx, s.db)
	if err != nil {
		return nil, nil, err
	}

	rows, err := s.db.QueryContext(ctx, s.q(selectIDPReviewsSQL))
	if err != nil {
		return nil, nil, storeFailure("read the sign-in reviews", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	reviews := []SignInReview{}

	for rows.Next() {
		var review SignInReview
		if err = rows.Scan(&review.Principal, &review.RuleID, &review.State); err != nil {
			return nil, nil, storeFailure("scan a sign-in review", err)
		}

		reviews = append(reviews, review)
	}

	if err = rows.Err(); err != nil {
		return nil, nil, storeFailure("read the sign-in reviews", err)
	}

	slices.SortFunc(reviews, func(a, b SignInReview) int {
		return cmp.Or(cmp.Compare(a.Principal, b.Principal), cmp.Compare(a.RuleID, b.RuleID))
	})

	return rules, reviews, nil
}

// CreateSignInRule writes a rule and answers it with its id. It takes the org
// admin, because a rule hands out roles to whoever the provider names.
func (s *Store) CreateSignInRule(ctx context.Context, who Subject, rule SignInRule) (SignInRule, error) {
	if !slices.Contains(signInRoles, rule.Role) {
		return SignInRule{}, unknownRelation.New("a sign-in rule gives viewer, operator, manager or admin").
			With(paramType(TypeDeviceGroup), paramRelation(rule.Role))
	}

	rule.ID = uuid.NewString()
	rule.IDPGroup = strings.TrimSpace(rule.IDPGroup)

	if rule.Role == RelAdmin {
		rule.DeviceGroup = ""
	}

	org := Object{typ: TypeOrg, id: bootstrapOrgName}

	err := s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerObject(ctx, tx, who, org); refused != nil {
			return 0, refused
		}

		if rule.Role != RelAdmin {
			group, err := NewObject(TypeDeviceGroup, rule.DeviceGroup)
			if err != nil {
				return 0, err
			}

			// A rule on a group that is gone would give nothing, so it is refused
			// in the words a group the caller may not change is.
			if refused := s.mayAdministerGroupOrg(ctx, tx, who, group); refused != nil {
				return 0, refused
			}
		}

		// A rule grants nothing until somebody signs in.
		moved.movedNoProjection()

		return s.rowsAffected(ctx, tx, insertIDPRuleSQL, "insert a sign-in rule",
			rule.ID, rule.IDPGroup, rule.DeviceGroup, string(rule.Role), boolInt(rule.Auto))
	})
	if err != nil {
		return SignInRule{}, err
	}

	return rule, nil
}

// SetSignInRuleAuto turns applying a rule's matches at once on or off. People
// already approved keep their role either way.
func (s *Store) SetSignInRuleAuto(ctx context.Context, who Subject, id string, auto bool) error {
	org := Object{typ: TypeOrg, id: bootstrapOrgName}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerObject(ctx, tx, who, org); refused != nil {
			return 0, refused
		}

		moved.movedNoProjection()

		return s.rowsAffected(ctx, tx, setIDPRuleAutoSQL, "set a sign-in rule's auto",
			boolInt(auto), id, boolInt(auto))
	})
}

// DeleteSignInRule removes a rule, its reviews and the roles it gave. A role
// another rule gives the same way stays until the person next signs in.
func (s *Store) DeleteSignInRule(ctx context.Context, who Subject, id string) error {
	org := Object{typ: TypeOrg, id: bootstrapOrgName}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerObject(ctx, tx, who, org); refused != nil {
			return 0, refused
		}

		rules, err := s.signInRules(ctx, tx)
		if err != nil {
			return 0, err
		}

		at := slices.IndexFunc(rules, func(r SignInRule) bool { return r.ID == id })
		if at < 0 {
			return 0, nil
		}

		rule := rules[at]
		shared := slices.ContainsFunc(rules, func(r SignInRule) bool {
			return r.ID != id && r.Role == rule.Role && r.DeviceGroup == rule.DeviceGroup
		})

		changed, err := s.rowsAffected(ctx, tx, deleteIDPRuleSQL, "delete a sign-in rule", id)
		if err != nil {
			return 0, err
		}

		if _, err = tx.ExecContext(ctx, s.q(deleteIDPReviewsOfRuleSQL), id); err != nil {
			return 0, storeFailure("delete a sign-in rule's reviews", err)
		}

		moved.movedNoProjection()

		if shared {
			return changed, nil
		}

		removed, err := s.takeBackRule(ctx, tx, rule, moved)

		return changed + removed, err
	})
}

// takeBackRule withdraws every grant this rule's role is, where a rule wrote it.
func (s *Store) takeBackRule(ctx context.Context, tx *sql.Tx, rule SignInRule, moved *scope) (int64, error) {
	probe, err := rule.tupleFor(Subject{typ: TypeUser, id: "probe"})
	if err != nil {
		return 0, err
	}

	principals, err := s.ruleGrantees(ctx, tx, probe)
	if err != nil {
		return 0, err
	}

	var changed int64

	for _, principal := range principals {
		tuple := probe
		tuple.subject = Subject{typ: TypeUser, id: principal}

		removed, removeErr := s.takeBack(ctx, tx, tuple, moved)
		if removeErr != nil {
			return 0, removeErr
		}

		changed += removed
	}

	return changed, nil
}

// ruleGrantees is every person a rule wrote this grant for. The rows are read
// to the end and closed before the caller writes on the same transaction.
func (s *Store) ruleGrantees(ctx context.Context, tx *sql.Tx, probe Tuple) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.q(selectIDPGrantsOnSQL),
		probe.object.typ.String(), probe.object.id, probe.relation.String())
	if err != nil {
		return nil, storeFailure("read the grants a sign-in rule wrote", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	var principals []string

	for rows.Next() {
		var principal string
		if err = rows.Scan(&principal); err != nil {
			return nil, storeFailure("scan a grant a sign-in rule wrote", err)
		}

		principals = append(principals, principal)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read the grants a sign-in rule wrote", err)
	}

	return principals, nil
}

// ReviewSignInMatch approves or rejects one person's match on a rule. An
// approval writes the role now, unless the person already holds it; a
// rejection takes back a role the rule gave.
func (s *Store) ReviewSignInMatch(ctx context.Context, who Subject, principal, ruleID string, approve bool) error {
	subject, err := NewSubject(TypeUser, principal)
	if err != nil {
		return err
	}

	org := Object{typ: TypeOrg, id: bootstrapOrgName}
	state := ReviewRejected

	if approve {
		state = ReviewApproved
	}

	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		if refused := s.mayAdministerObject(ctx, tx, who, org); refused != nil {
			return 0, refused
		}

		rules, readErr := s.signInRules(ctx, tx)
		if readErr != nil {
			return 0, readErr
		}

		at := slices.IndexFunc(rules, func(r SignInRule) bool { return r.ID == ruleID })
		if at < 0 {
			return 0, accessDenied.New("no such sign-in rule").With(paramObject(org))
		}

		changed, writeErr := s.rowsAffected(ctx, tx, setIDPReviewSQL, "review a sign-in match",
			state, principal, ruleID, state)
		if writeErr != nil || changed == 0 {
			return changed, writeErr
		}

		moved.movedNoProjection()

		tuple, tupleErr := rules[at].tupleFor(subject)
		if tupleErr != nil {
			return 0, tupleErr
		}

		var applied int64
		if approve {
			applied, writeErr = s.give(ctx, tx, tuple, moved)
		} else {
			applied, writeErr = s.takeBack(ctx, tx, tuple, moved)
		}

		return changed + applied, writeErr
	})
}

// SyncSignInGroups makes the roles rules gave this person match the provider
// groups they signed in with. A rule they now match adds its role, or waits
// for review when it is not automatic; a rule they no longer match takes its
// role back. A role an admin gave by hand is never touched.
//
// It is the server acting on the admin's rules, so it takes no caller.
func (s *Store) SyncSignInGroups(ctx context.Context, principal string, groups []string) (SignInSync, error) {
	subject, err := NewSubject(TypeUser, principal)
	if err != nil {
		return SignInSync{}, err
	}

	var out SignInSync

	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, moved *scope) (int64, error) {
		out = SignInSync{}

		rules, readErr := s.signInRules(ctx, tx)
		if readErr != nil {
			return 0, readErr
		}

		matched := MatchSignInRules(rules, groups)

		wanted, recorded, syncErr := s.recordMatches(ctx, tx, subject, matched, &out, moved)
		if syncErr != nil {
			return 0, syncErr
		}

		applied, syncErr := s.applySignInGrants(ctx, tx, subject, wanted, &out, moved)

		return recorded + applied, syncErr
	})
	if err != nil {
		return SignInSync{}, err
	}

	return out, nil
}

// recordMatches brings the person's reviews in line with the rules they match
// and answers the grants their approved matches want. A new match on an
// automatic rule is approved at once, and one on a reviewed rule waits. A
// rule they no longer match forgets them, so matching again asks again.
func (s *Store) recordMatches(
	ctx context.Context, tx *sql.Tx, subject Subject, matched []SignInRule, out *SignInSync, moved *scope,
) ([]Tuple, int64, error) {
	reviews, err := s.reviewsOf(ctx, tx, subject.id)
	if err != nil {
		return nil, 0, err
	}

	var (
		changed int64
		wanted  []Tuple
	)

	for _, rule := range matched {
		state, seen := reviews[rule.ID]
		if !seen {
			// An automatic rule records the match as approved, so turning
			// auto off later keeps the people it already gave the role.
			state = ReviewPending
			if rule.Auto {
				state = ReviewApproved
			} else {
				out.Pending = append(out.Pending, rule.ID)
			}

			if _, err = tx.ExecContext(ctx, s.q(insertIDPReviewSQL), subject.id, rule.ID, state); err != nil {
				return nil, 0, storeFailure("record a sign-in match", err)
			}

			moved.movedNoProjection()

			changed++
		}

		if state != ReviewApproved {
			continue
		}

		tuple, tupleErr := rule.tupleFor(subject)
		if tupleErr != nil {
			return nil, 0, tupleErr
		}

		wanted = append(wanted, tuple)
	}

	for id := range reviews {
		if slices.ContainsFunc(matched, func(r SignInRule) bool { return r.ID == id }) {
			continue
		}

		if _, err = tx.ExecContext(ctx, s.q(deleteIDPReviewSQL), subject.id, id); err != nil {
			return nil, 0, storeFailure("forget a sign-in match", err)
		}

		moved.movedNoProjection()

		changed++
	}

	return wanted, changed, nil
}

// applySignInGrants takes back every grant a rule wrote for the person that
// is no longer wanted, and gives the wanted ones they lack.
func (s *Store) applySignInGrants(
	ctx context.Context, tx *sql.Tx, subject Subject, wanted []Tuple, out *SignInSync, moved *scope,
) (int64, error) {
	owned, err := s.ownedBy(ctx, tx, subject)
	if err != nil {
		return 0, err
	}

	var changed int64

	for _, tuple := range owned {
		if slices.Contains(wanted, tuple) {
			continue
		}

		removed, removeErr := s.takeBack(ctx, tx, tuple, moved)
		if removeErr != nil {
			return 0, removeErr
		}

		if removed > 0 {
			out.Removed = append(out.Removed, tuple)
		}

		changed += removed
	}

	for _, tuple := range wanted {
		added, addErr := s.give(ctx, tx, tuple, moved)
		if addErr != nil {
			return 0, addErr
		}

		if added > 0 {
			out.Added = append(out.Added, tuple)
		}

		changed += added
	}

	return changed, nil
}

// give writes a rule's grant and records that a rule wrote it. A grant the
// person already holds and no rule wrote is an admin's, and stays theirs.
func (s *Store) give(ctx context.Context, tx *sql.Tx, tuple Tuple, moved *scope) (int64, error) {
	var held int
	if err := tx.QueryRowContext(ctx, s.q(selectTupleExistsSQL), tupleArgs(tuple)...).Scan(&held); err != nil {
		return 0, storeFailure("read whether a grant is held", err)
	}

	owned, err := s.owns(ctx, tx, tuple)
	if err != nil {
		return 0, err
	}

	switch {
	case held > 0:
		return 0, nil
	case !owned:
		if _, err = tx.ExecContext(ctx, s.q(insertIDPGrantSQL), ownedArgs(tuple)...); err != nil {
			return 0, storeFailure("record a sign-in grant", err)
		}
	}

	moved.moved(tuple.object)

	return s.rowsAffected(ctx, tx, insertTupleSQL, "insert a sign-in grant", tupleArgs(tuple)...)
}

// takeBack withdraws a grant a rule wrote, and nothing else.
func (s *Store) takeBack(ctx context.Context, tx *sql.Tx, tuple Tuple, moved *scope) (int64, error) {
	forgot, err := s.rowsAffected(ctx, tx, deleteIDPGrantSQL, "forget a sign-in grant", ownedArgs(tuple)...)
	if err != nil || forgot == 0 {
		return 0, err
	}

	moved.moved(tuple.object)

	removed, err := s.rowsAffected(ctx, tx, deleteTupleSQL, "delete a sign-in grant", tupleArgs(tuple)...)

	return forgot + removed, err
}

// owns reports whether a rule wrote this grant.
func (s *Store) owns(ctx context.Context, tx *sql.Tx, tuple Tuple) (bool, error) {
	owned, err := s.ownedBy(ctx, tx, tuple.subject)
	if err != nil {
		return false, err
	}

	return slices.Contains(owned, tuple), nil
}

// ownedBy is every grant a rule wrote for this person.
func (s *Store) ownedBy(ctx context.Context, tx *sql.Tx, subject Subject) ([]Tuple, error) {
	rows, err := tx.QueryContext(ctx, s.q(selectIDPGrantsOfSQL), subject.id)
	if err != nil {
		return nil, storeFailure("read the sign-in grants", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	var out []Tuple

	for rows.Next() {
		var objectType, objectID, relation string
		if err = rows.Scan(&objectType, &objectID, &relation); err != nil {
			return nil, storeFailure("scan a sign-in grant", err)
		}

		object, objectErr := NewObject(Type(objectType), objectID)
		if objectErr != nil {
			return nil, objectErr
		}

		tuple, tupleErr := NewTuple(object, Relation(relation), subject)
		if tupleErr != nil {
			return nil, tupleErr
		}

		out = append(out, tuple)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read the sign-in grants", err)
	}

	return out, nil
}

// ownedArgs is a grant as authz_idp_grant keys it. The subject is always a
// user, so its id is enough.
func ownedArgs(t Tuple) []any {
	return []any{t.object.typ.String(), t.object.id, t.relation.String(), t.subject.id}
}

// forgetSignInGrant makes a grant an admin wrote by hand theirs, so no sync
// takes it back. It answers how many records it dropped.
func (s *Store) forgetSignInGrant(ctx context.Context, tx *sql.Tx, tuple Tuple) (int64, error) {
	if tuple.subject.typ != TypeUser || tuple.subject.rel != "" {
		return 0, nil
	}

	return s.rowsAffected(ctx, tx, deleteIDPGrantSQL, "hand a sign-in grant to the admin", ownedArgs(tuple)...)
}

// forgetSignInGroup drops the rules on a printer group being deleted, and the
// record of what they wrote. The grants themselves go with the group.
func (s *Store) forgetSignInGroup(ctx context.Context, tx *sql.Tx, group string) error {
	rules, err := s.signInRules(ctx, tx)
	if err != nil {
		return err
	}

	for _, rule := range rules {
		if rule.DeviceGroup != group {
			continue
		}

		if _, err = tx.ExecContext(ctx, s.q(deleteIDPReviewsOfRuleSQL), rule.ID); err != nil {
			return storeFailure("delete a sign-in rule's reviews", err)
		}
	}

	if _, err = tx.ExecContext(ctx, s.q(deleteIDPRulesOnGroupSQL), group); err != nil {
		return storeFailure("delete the sign-in rules on a group", err)
	}

	if _, err = tx.ExecContext(ctx, s.q(deleteIDPGrantsOnGroupSQL), group); err != nil {
		return storeFailure("forget the sign-in grants on a group", err)
	}

	return nil
}

func (s *Store) signInRules(ctx context.Context, q queryer) ([]SignInRule, error) {
	rows, err := q.QueryContext(ctx, s.q(selectIDPRulesSQL))
	if err != nil {
		return nil, storeFailure("read the sign-in rules", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	out := []SignInRule{}

	for rows.Next() {
		var (
			rule SignInRule
			role string
			auto int
		)
		if err = rows.Scan(&rule.ID, &rule.IDPGroup, &rule.DeviceGroup, &role, &auto); err != nil {
			return nil, storeFailure("scan a sign-in rule", err)
		}

		rule.Role = Relation(role)
		rule.Auto = auto == 1
		out = append(out, rule)
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read the sign-in rules", err)
	}

	// Sorted here, not in SQL, because the two engines order TEXT differently.
	slices.SortFunc(out, func(a, b SignInRule) int {
		return cmp.Or(
			cmp.Compare(boolInt(a.IDPGroup == ""), boolInt(b.IDPGroup == "")),
			cmp.Compare(strings.ToLower(a.IDPGroup), strings.ToLower(b.IDPGroup)),
			cmp.Compare(a.ID, b.ID),
		)
	})

	return out, nil
}

func (s *Store) reviewsOf(ctx context.Context, tx *sql.Tx, principal string) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, s.q(selectIDPReviewsOfSQL), principal)
	if err != nil {
		return nil, storeFailure("read a person's sign-in reviews", err)
	}

	defer func() { _ = rows.Close() }() // the scan error below is the one worth reporting

	out := map[string]string{}

	for rows.Next() {
		var rule, state string
		if err = rows.Scan(&rule, &state); err != nil {
			return nil, storeFailure("scan a sign-in review", err)
		}

		out[rule] = state
	}

	if err = rows.Err(); err != nil {
		return nil, storeFailure("read a person's sign-in reviews", err)
	}

	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}

	return 0
}
