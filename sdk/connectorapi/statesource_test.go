package connectorapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

const (
	readyVerb    = connectorapi.VerbSetPrinterReady
	readySession = connectorapi.Capability("core.command.set_printer_ready#session_id")
	readyEpoch   = connectorapi.Capability("core.command.set_printer_ready#epoch")
)

func readySet(session, epoch *connectorapi.StateSource) connectorapi.Set {
	return connectorapi.Set{
		readyVerb:    {Flag: true},
		readySession: {Flag: true, Kind: connectorapi.KindString, Required: true, StateSource: session},
		readyEpoch: {
			Flag: true, Kind: connectorapi.KindInteger, Required: true, Min: 1, HasMin: true, StateSource: epoch,
		},
	}
}

func source(path, field string) *connectorapi.StateSource {
	return &connectorapi.StateSource{Path: path, Field: field}
}

func TestStateSourceAcceptsABoundRequiredScalar(t *testing.T) {
	t.Parallel()

	set := readySet(source("/vendor/readiness", "session_id"), source("/vendor/readiness", "epoch"))
	if problems := set.Problems(); len(problems) != 0 {
		t.Fatalf("a well-formed state source was refused: %v", problems)
	}
}

func TestStateSourceRefusesWhatAClientCannotFollowSafely(t *testing.T) {
	t.Parallel()

	good := source("/vendor/readiness", "epoch")
	for name, set := range map[string]connectorapi.Set{
		"on a verb": {readyVerb: {Flag: true, StateSource: good}},
		"optional": {readyVerb: {Flag: true},
			readyEpoch: {Flag: true, Kind: connectorapi.KindInteger, StateSource: good}},
		"with a default": {readyVerb: {Flag: true},
			readyEpoch: {Flag: true, Kind: connectorapi.KindInteger, Default: "1", StateSource: good}},
		"with a closed set": {readyVerb: {Flag: true},
			readyEpoch: {Flag: true, Kind: connectorapi.KindInteger, Required: true, Supported: []string{"1"},
				StateSource: good}},
		"a number":  {readyVerb: {Flag: true}, readyEpoch: {Flag: true, Kind: connectorapi.KindNumber, Required: true, StateSource: good}},
		"a boolean": {readyVerb: {Flag: true}, readyEpoch: {Flag: true, Kind: connectorapi.KindBoolean, Required: true, StateSource: good}},
		"opaque":    {readyVerb: {Flag: true}, readyEpoch: {Flag: true, Kind: connectorapi.KindOpaque, Required: true, StateSource: good}},
		"two state objects for one verb": readySet(source("/vendor/readiness", "session_id"),
			source("/vendor/other", "epoch")),
	} {
		if len(set.Problems()) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}

	for _, bad := range []*connectorapi.StateSource{
		source("", "epoch"), source("vendor/readiness", "epoch"), source("/", "epoch"),
		source("/vendor//readiness", "epoch"), source("/vendor/../readiness", "epoch"),
		source("/Vendor/readiness", "epoch"), source("/vendor/readiness ", "epoch"),
		source("/vendor/~1/readiness", "epoch"), source("/a/b/c/d/e", "epoch"),
		source("/"+strings.Repeat("a", 64), "epoch"), source("/vendor/__proto__", "epoch"),
		source("/vendor/constructor", "epoch"), source("/prototype", "epoch"),
		source("/vendor/readiness", ""), source("/vendor/readiness", "Epoch"),
		source("/vendor/readiness", "__proto__"), source("/vendor/readiness", "constructor"),
		source("/vendor/readiness", "hasownproperty"), source("/vendor/readiness", "a.b"),
		source("/vendor/readiness", "1epoch"), source("/vendor/readiness", strings.Repeat("a", 33)),
		source("/vendor/readiness", "epoch/x"), source("/vendor/readiness", "épоch"),
	} {
		set := connectorapi.Set{readyVerb: {Flag: true},
			readyEpoch: {Flag: true, Kind: connectorapi.KindInteger, Required: true, StateSource: bad}}
		if len(set.Problems()) == 0 {
			t.Errorf("pointer %+v accepted", *bad)
		}
	}
}

// The verb's fate on a mismatch is decided here, not assumed: the argument is
// kept, still required, with no source, so the verb is still offered and a
// client must treat it as unbindable rather than as a one-tap command.
func TestIntersectKeepsAStateSourceOnlyWhenBothSidesAgree(t *testing.T) {
	t.Parallel()

	same := readySet(source("/vendor/readiness", "session_id"), source("/vendor/readiness", "epoch"))
	if got := same.Intersect(same)[readyEpoch].StateSource; got == nil || *got != *source("/vendor/readiness", "epoch") {
		t.Fatalf("equal sources not kept: %+v", got)
	}

	for name, other := range map[string]connectorapi.Set{
		"one side lacks it":   readySet(nil, nil),
		"another field":       readySet(source("/vendor/readiness", "session_id"), source("/vendor/readiness", "generation")),
		"another state key":   readySet(source("/vendor/other", "session_id"), source("/vendor/other", "epoch")),
		"other side has none": readySet(source("/vendor/readiness", "session_id"), nil),
	} {
		for _, merged := range []connectorapi.Set{same.Intersect(other), other.Intersect(same)} {
			if !merged.Has(readyVerb) {
				t.Errorf("%s: verb dropped", name)
			}

			epoch, ok := merged[readyEpoch]
			if !ok || !epoch.Required {
				t.Errorf("%s: required argument lost: %+v", name, epoch)
			}

			if epoch.StateSource != nil {
				t.Errorf("%s: unequal source kept: %+v", name, *epoch.StateSource)
			}

			if problems := merged.Problems(); len(problems) != 0 {
				t.Errorf("%s: merged set has problems: %v", name, problems)
			}
		}
	}
}

// An invalid source is a descriptor problem: Prune removes the argument, and
// because the argument is required the verb goes with it.
func TestPruneDropsTheVerbOfAnUnfollowableRequiredSource(t *testing.T) {
	t.Parallel()

	set := readySet(source("/vendor/readiness", "session_id"), source("/vendor/../x", "epoch"))
	sound, removed, _ := set.Prune()

	if sound.Has(readyVerb) || sound.Has(readyEpoch) {
		t.Fatalf("verb or argument kept: %v", sound)
	}

	if len(removed) == 0 {
		t.Fatal("nothing reported removed")
	}
}

func TestStateSourceTravelsAsJSONAndIsAbsentWhenUnset(t *testing.T) {
	t.Parallel()

	plain, err := json.Marshal(connectorapi.Value{Flag: true, Kind: connectorapi.KindInteger, Required: true})
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(plain), "state_source") {
		t.Fatalf("a value without a source names one: %s", plain)
	}

	bound := connectorapi.Value{Flag: true, Kind: connectorapi.KindInteger, Required: true,
		StateSource: source("/vendor/readiness", "epoch")}

	raw, err := json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(raw), `"state_source":{"path":"/vendor/readiness","field":"epoch"}`) {
		t.Fatalf("source not encoded: %s", raw)
	}

	var back connectorapi.Value
	if err = json.Unmarshal(raw, &back); err != nil || back.StateSource == nil || *back.StateSource != *bound.StateSource {
		t.Fatalf("round trip lost the source: %+v %v", back, err)
	}
}

func TestDigestIsUnchangedWithoutASourceAndSeparatesOne(t *testing.T) {
	t.Parallel()

	plain := readySet(nil, nil)
	bound := readySet(source("/vendor/readiness", "session_id"), source("/vendor/readiness", "epoch"))
	other := readySet(source("/vendor/readiness", "session_id"), source("/vendor/readiness", "generation"))

	// Pinned from the unchanged 5ae8 baseline source: a set with no source
	// hashes exactly as it did before StateSource existed.
	const before = "ba54cec2941b5d59138bf12cd528df4fe8868cc01a869ba0206127b7eedf42b7"
	if plain.Digest() != before {
		t.Fatalf("digest of a set without a source moved: %s", plain.Digest())
	}

	if plain.Digest() == bound.Digest() || bound.Digest() == other.Digest() {
		t.Fatal("a source does not change the digest")
	}
}
