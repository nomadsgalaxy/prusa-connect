package app

// What a listing tells a client about how it may be narrowed and ordered: the
// values present in the caller's own fleet with the count each would list, and
// the sort fields on offer. It is computed in the walk the listing already
// makes, so describing the fleet costs no statement the page did not.

import (
	"slices"
	"strings"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
)

// The order a toolbar draws the filters in.
const (
	filterSearch   = "search"
	filterState    = "state"
	filterModel    = "model"
	filterSeverity = "severity"
	filterTag      = "tag"
	filterSource   = "source"
	filterGroup    = "group"
)

// listingSorts is every field the fleet may be ordered by, with the direction
// a person reading it expects first. A last-seen order reads newest first.
//
//nolint:gochecknoglobals // a read-only table.
var listingSorts = []httpapi.DeviceSort{
	{Field: sortByUrgency, DefaultOrder: orderAscending},
	{Field: sortByName, DefaultOrder: orderAscending},
	{Field: sortByModel, DefaultOrder: orderAscending},
	{Field: sortByState, DefaultOrder: orderAscending},
	{Field: sortBySeen, DefaultOrder: orderDescending},
	{Field: sortByID, DefaultOrder: orderAscending},
	{Field: sortByCamera, DefaultOrder: orderAscending},
	{Field: sortBySource, DefaultOrder: orderAscending},
}

// tally counts one dimension's values by a folded key and keeps the first
// spelling a device carried, so "MK4S" and "mk4s" are one chip spelled as a
// machine spells it. A value only the request chose is spelled as the request
// spelled it, until a device carrying it turns up.
type tally struct {
	spelling map[string]string
	chosen   map[string]string
	counts   map[string]int
}

func newTally() *tally {
	return &tally{spelling: map[string]string{}, chosen: map[string]string{}, counts: map[string]int{}}
}

// add lists value, spelled as a device carries it, and counts one printer
// under it when counted is set.
func (t *tally) add(fold func(string) string, value string, counted bool) {
	if value == "" {
		return
	}

	key := fold(value)
	if _, held := t.spelling[key]; !held {
		t.spelling[key] = value
	}

	if counted {
		t.counts[key]++
	} else {
		t.counts[key] += 0
	}
}

// keep lists a chosen value even when no printer carries it.
func (t *tally) keep(fold func(string) string, value string) {
	key := fold(value)
	if _, held := t.chosen[key]; !held {
		t.chosen[key] = value
	}

	t.counts[key] += 0
}

func (t *tally) spelled(key string) string {
	if spelling, held := t.spelling[key]; held {
		return spelling
	}

	return t.chosen[key]
}

// values is the dimension's values in the order a person reads them.
func (t *tally) values() []httpapi.DeviceFilterValue {
	out := make([]httpapi.DeviceFilterValue, 0, len(t.counts))
	for key, count := range t.counts {
		out = append(out, httpapi.DeviceFilterValue{Value: t.spelled(key), Count: count})
	}

	slices.SortFunc(out, func(a, b httpapi.DeviceFilterValue) int {
		if foldedLess(a.Value, b.Value) {
			return -1
		}

		if foldedLess(b.Value, a.Value) {
			return 1
		}

		return 0
	})

	return out
}

func tagFold(tag string) string { return strings.ToLower(withoutJoiners(tag)) }

// facets is the tallies of one listing request.
type facets struct {
	state, model, tag, severity, source, group *tally

	// groupNames is what a person reads for each group id the tally counts.
	groupNames map[string]string
}

// newFacets seeds the tallies with what the request chose, spelled as the
// request spelled it.
func newFacets(filter deviceFilter, query httpapi.DeviceQuery) facets {
	out := facets{
		state: newTally(), model: newTally(), tag: newTally(), severity: newTally(), source: newTally(),
		group: newTally(), groupNames: map[string]string{},
	}

	for _, value := range trimmed(query.States) {
		out.state.keep(strings.ToLower, value)
	}

	for _, value := range trimmed(query.Models) {
		out.model.keep(strings.ToLower, value)
	}

	for _, value := range filter.tags {
		out.tag.keep(tagFold, value)
	}

	for _, value := range []string{severityError, severityWarning, severityInfo} {
		out.severity.keep(strings.ToLower, value)
	}

	for _, value := range trimmed(query.Sources) {
		out.source.keep(strings.ToLower, value)
	}

	for _, value := range filter.groups {
		out.group.keep(strings.ToLower, value)
	}

	return out
}

// count adds one device to every dimension whose other clauses it passes.
func (f facets) count(
	match clauseMatch, facts deviceFacts, tags []string, issues []httpapi.DeviceIssue, groups []authz.DeviceGroup,
) {
	// Each dimension reads the match with its own clause taken as passed.
	state, model, severity, source, inGroup := match, match, match, match, match
	state.state, model.model, severity.severity, source.source, inGroup.group = true, true, true, true, true

	f.state.add(strings.ToLower, facts.listedState(), state.all())
	f.model.add(strings.ToLower, facts.model, model.all())

	// A printer counts under local or under its server and every server above
	// that one, because choosing any of them lists it.
	if !facts.sourced {
		f.source.add(strings.ToLower, sourceLocal, source.all())
	}

	for index := range len(facts.sourcePath) {
		if facts.sourcePath[index] == '/' {
			f.source.add(strings.ToLower, facts.sourcePath[:index], source.all())
		}
	}

	if facts.sourced {
		f.source.add(strings.ToLower, facts.sourcePath, source.all())
	}

	// The tag filter is an AND, so a tag's count is the printers carrying
	// every chosen tag and this one: the clause itself stays applied.
	seen := map[string]bool{}

	for _, tag := range tags {
		if key := tagFold(tag); !seen[key] {
			seen[key] = true
			f.tag.add(tagFold, tag, match.all())
		}
	}

	seen = map[string]bool{}

	for _, issue := range issues {
		if !seen[issue.Severity] {
			seen[issue.Severity] = true
			f.severity.add(strings.ToLower, issue.Severity, severity.all())
		}
	}

	for _, group := range groups {
		f.groupNames[group.ID] = group.Name
		f.group.add(strings.ToLower, group.ID, inGroup.all())
	}
}

// describe is the filters the page advertises, in toolbar order.
func (f facets) describe() []httpapi.DeviceFilter {
	severity := f.severity.values()
	slices.SortFunc(severity, func(a, b httpapi.DeviceFilterValue) int {
		return severityPlace(a.Value) - severityPlace(b.Value)
	})

	return []httpapi.DeviceFilter{
		{Param: filterSearch, Kind: "text", MaxLength: maxSearchLength},
		{Param: filterState, Kind: "multi", Values: f.state.values()},
		{Param: filterModel, Kind: "multi", Values: f.model.values()},
		{Param: filterSeverity, Kind: "multi", Values: severity},
		{Param: filterTag, Kind: "multi", Values: f.tag.values()},
		{Param: filterSource, Kind: "multi", Values: f.source.values()},
		{Param: filterGroup, Kind: "multi", Values: f.groupValues()},
	}
}

// groupValues is the group tally with each id's name as its label, in name
// order. A chosen group no visible printer is in keeps its id and no name,
// so a request for a group says nothing about a group the caller cannot see.
func (f facets) groupValues() []httpapi.DeviceFilterValue {
	values := f.group.values()
	for index := range values {
		values[index].Label = f.groupNames[values[index].Value]
	}

	slices.SortStableFunc(values, func(a, b httpapi.DeviceFilterValue) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})

	return values
}

// severityPlace is worst first, the order the strip draws its chips in.
func severityPlace(severity string) int {
	return slices.Index([]string{severityError, severityWarning, severityInfo}, severity)
}

// trimmed is the chosen values with the blank ones dropped, in the caller's
// spelling.
func trimmed(values []string) []string {
	out := make([]string, 0, len(values))

	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}

	return out
}
