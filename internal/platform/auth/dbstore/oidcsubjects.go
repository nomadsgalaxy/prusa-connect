package dbstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/prusa3d/prusa-connect/internal/platform/auth"
)

// The statements over the subject table, written once with '?' for both
// engines.
const (
	oidcSubjectColumns = `principal, issuer, subject, display_name, email, first_seen, last_seen`

	// first_seen is written once. Every later sign-in replaces the rest.
	recordOIDCSubjectSQL = `INSERT INTO auth_oidc_subject (` + oidcSubjectColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (principal) DO UPDATE SET issuer = excluded.issuer, subject = excluded.subject,
			display_name = excluded.display_name, email = excluded.email, last_seen = excluded.last_seen`

	// A read answers the name an administrator set in place of the provider's.
	// Record never writes display_name_set, so a sign-in can't undo it.
	readOIDCSubjectColumns = `principal, issuer, subject,
		CASE WHEN display_name_set <> '' THEN display_name_set ELSE display_name END, email, first_seen, last_seen`

	selectOIDCSubjectSQL = `SELECT ` + readOIDCSubjectColumns + ` FROM auth_oidc_subject WHERE principal = ?`

	listOIDCSubjectsSQL = `SELECT ` + readOIDCSubjectColumns + ` FROM auth_oidc_subject WHERE issuer = ?
		ORDER BY first_seen, principal`

	setOIDCDisplayNameSQL = `UPDATE auth_oidc_subject SET display_name_set = ? WHERE principal = ?`
)

// OIDCSubjects is auth.OIDCSubjects over the host's database.
type OIDCSubjects struct {
	db     *sql.DB
	engine Engine
}

var _ auth.OIDCSubjects = (*OIDCSubjects)(nil)

// NewOIDCSubjects returns the subject store over an open handle.
func NewOIDCSubjects(db *sql.DB, engine Engine) (*OIDCSubjects, error) {
	if db == nil {
		return nil, errors.New("dbstore: a subject store needs an open database handle")
	}

	if err := checkEngine(engine); err != nil {
		return nil, err
	}

	return &OIDCSubjects{db: db, engine: engine}, nil
}

// Record writes a person at a sign-in.
func (s *OIDCSubjects) Record(ctx context.Context, subject auth.OIDCSubject) error {
	if subject.Principal == "" || subject.Issuer == "" || subject.Subject == "" {
		return errors.New("dbstore: a subject record needs a principal, an issuer and a subject")
	}

	_, err := s.db.ExecContext(ctx, s.engine.Q(recordOIDCSubjectSQL),
		subject.Principal, subject.Issuer, subject.Subject, subject.DisplayName, subject.Email,
		subject.FirstSeen.UTC(), subject.LastSeen.UTC())
	if err != nil {
		return fmt.Errorf("record the sign-in of %q: %w", subject.Principal, err)
	}

	return nil
}

// SetDisplayName sets the name a person is shown under, kept across their
// sign-ins. An empty name goes back to the provider's.
func (s *OIDCSubjects) SetDisplayName(ctx context.Context, principal, name string) error {
	result, err := s.db.ExecContext(ctx, s.engine.Q(setOIDCDisplayNameSQL), name, principal)
	if err != nil {
		return fmt.Errorf("set the name of %q: %w", principal, err)
	}

	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("set the name of %q: %w", principal, err)
	}

	if changed == 0 {
		return auth.ErrNoOIDCSubject
	}

	return nil
}

// Get returns the person under a bare user id, or auth.ErrNoOIDCSubject.
func (s *OIDCSubjects) Get(ctx context.Context, principal string) (auth.OIDCSubject, error) {
	var found auth.OIDCSubject

	err := scanOIDCSubject(s.db.QueryRowContext(ctx, s.engine.Q(selectOIDCSubjectSQL), principal), &found)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return auth.OIDCSubject{}, auth.ErrNoOIDCSubject
	case err != nil:
		return auth.OIDCSubject{}, fmt.Errorf("read the sign-in of %q: %w", principal, err)
	}

	return found, nil
}

// List returns everybody whose last sign-in was at issuer, first sign-in
// first. The issuer is compared as Record wrote it.
func (s *OIDCSubjects) List(ctx context.Context, issuer string) ([]auth.OIDCSubject, error) {
	rows, err := s.db.QueryContext(ctx, s.engine.Q(listOIDCSubjectsSQL), issuer)
	if err != nil {
		return nil, fmt.Errorf("list the sign-ins: %w", err)
	}
	defer rows.Close()

	out := []auth.OIDCSubject{}

	for rows.Next() {
		var found auth.OIDCSubject
		if err = scanOIDCSubject(rows, &found); err != nil {
			return nil, fmt.Errorf("read a sign-in: %w", err)
		}

		out = append(out, found)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list the sign-ins: %w", err)
	}

	return out, nil
}

// scanOIDCSubject reads one row in oidcSubjectColumns order, times in UTC.
func scanOIDCSubject(row interface{ Scan(dest ...any) error }, into *auth.OIDCSubject) error {
	if err := row.Scan(&into.Principal, &into.Issuer, &into.Subject, &into.DisplayName, &into.Email,
		&into.FirstSeen, &into.LastSeen); err != nil {
		return err
	}

	into.FirstSeen = into.FirstSeen.UTC()
	into.LastSeen = into.LastSeen.UTC()

	return nil
}
