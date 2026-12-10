package di

import (
	"sort"
	"strings"
	"testing"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
)

type orderedThing interface {
	ID() string
}

type orderedBase struct{ id string }

func (b *orderedBase) ID() string { return b.id }

// Distinct types, because an auto-group member is also provided as itself.
type orderedA struct{ orderedBase }
type orderedB struct{ orderedBase }
type orderedC struct{ orderedBase }
type orderedD struct{ orderedBase }
type orderedE struct{ orderedBase }
type orderedF struct{ orderedBase }
type orderedG struct{ orderedBase }

// notOrdered is in no auto-group and never given metadata: metadata is keyed
// by address, so a dead registered value of this type could leak into the
// test that expects none.
type notOrdered struct{ id string }

// priorityMarker only exists to switch an app onto the Priority path.
type priorityMarker struct{ id string }

// orderedThingNodes declares members at the root, in nested modules, in
// Options and behind conditions. b is a constructor; the rest are supplied.
func orderedThingNodes(things *[]orderedThing) []any {
	return []any{
		AutoGroup[orderedThing]("ordered-things"),
		Supply(&orderedA{orderedBase{"a"}}),
		Module("outer",
			Provide(func() *orderedB { return &orderedB{orderedBase{"b"}} }),
			Module("inner", Supply(&orderedC{orderedBase{"c"}})),
		),
		Options(Supply(&orderedD{orderedBase{"d"}})),
		If(true, Supply(&orderedE{orderedBase{"e"}})),
		If(false, Supply(&orderedF{orderedBase{"skipped"}})),
		Supply(&orderedG{orderedBase{"g"}}),
		Populate(things, Group("ordered-things")),
	}
}

// buildOrderIndexes builds the app and returns each member's order index.
func buildOrderIndexes(t *testing.T, extra ...any) map[string]int {
	t.Helper()
	var things []orderedThing
	app := fxtest.New(t, App(append(orderedThingNodes(&things), extra...)...).Build())
	app.RequireStart().RequireStop()
	indexes := map[string]int{}
	for _, thing := range things {
		index, ok := OrderIndex(thing)
		if !ok {
			t.Fatalf("%q has no order index", thing.ID())
		}
		indexes[thing.ID()] = index
	}
	return indexes
}

func idsByIndex(indexes map[string]int) string {
	ids := make([]string, 0, len(indexes))
	for id := range indexes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return indexes[ids[i]] < indexes[ids[j]] })
	return strings.Join(ids, ",")
}

// Without any Priority, auto-group members are numbered depth-first in the
// order they are declared, through modules, Options and conditions alike.
func TestAutoGroupOrderIndexFollowsDeclarationWithoutPriority(t *testing.T) {
	first := buildOrderIndexes(t)
	if got, want := idsByIndex(first), "a,b,c,d,e,g"; got != want {
		t.Fatalf("members by order index = %s, want %s (%v)", got, want, first)
	}
	seen := map[int]bool{}
	for id, index := range first {
		if seen[index] {
			t.Fatalf("order index %d is shared (%s): %v", index, id, first)
		}
		seen[index] = true
	}
	// dig reshuffles the group on every build; the indexes must not move.
	for i := 0; i < 20; i++ {
		again := buildOrderIndexes(t)
		for id, index := range first {
			if again[id] != index {
				t.Fatalf("build %d: indexes %v, first build %v", i, again, first)
			}
		}
	}
}

// The index is the one the Priority path already assigns.
func TestAutoGroupOrderIndexMatchesPriorityPath(t *testing.T) {
	plain := buildOrderIndexes(t)
	withPriority := buildOrderIndexes(t, Supply(&priorityMarker{id: "p"}, Priority(Normal)))
	for id, index := range plain {
		if withPriority[id] != index {
			t.Fatalf("indexes without priority %v, with priority %v", plain, withPriority)
		}
	}
}

// Explicit priorities still win, and the Priority path still sorts the group
// itself, with unprioritised members in declaration order.
func TestAutoGroupPriorityStillOrdersMixedGroup(t *testing.T) {
	for i := 0; i < 20; i++ {
		var things []orderedThing
		app := fxtest.New(t, App(
			AutoGroup[orderedThing]("ordered-things"),
			Supply(&orderedA{orderedBase{"a"}}),
			Supply(&orderedB{orderedBase{"b"}}, Priority(Latest)),
			Supply(&orderedC{orderedBase{"c"}}, Priority(Earliest)),
			Supply(&orderedD{orderedBase{"d"}}),
			Populate(&things, Group("ordered-things")),
		).Build())
		app.RequireStart().RequireStop()
		ids := make([]string, len(things))
		for j, thing := range things {
			ids[j] = thing.ID()
		}
		if got, want := strings.Join(ids, ","), "c,a,d,b"; got != want {
			t.Fatalf("build %d: group order %s, want %s", i, got, want)
		}
	}
}

// Without Priority, providers outside every auto-group get no metadata,
// including members of a plain Group.
func TestAutoGroupOrderLeavesOtherProvidersAlone(t *testing.T) {
	var member *orderedA
	var plain *notOrdered
	var grouped []*notOrdered
	app := fxtest.New(t, App(
		AutoGroup[orderedThing]("ordered-things"),
		Supply(&orderedA{orderedBase{"a"}}),
		Supply(&notOrdered{id: "plain"}),
		Provide(func() *notOrdered { return &notOrdered{id: "grouped"} }, Group("plain-group")),
		Populate(&member),
		Populate(&plain),
		Populate(&grouped, Group("plain-group")),
	).Build())
	app.RequireStart().RequireStop()

	if _, ok := OrderIndex(member); !ok {
		t.Fatal("auto-group member has no order index")
	}
	if _, ok := ReflectMetadataAny(plain); ok {
		t.Fatal("provider outside any group got metadata")
	}
	if len(grouped) != 1 {
		t.Fatalf("expected 1 plain-group value, got %d", len(grouped))
	}
	if _, ok := ReflectMetadataAny(grouped[0]); ok {
		t.Fatal("plain Group member got metadata")
	}
}

// idleDep is only provided behind If(false), like a serve-only dependency
// under cmd.OnRun when another command runs.
type idleDep struct{}

// taggedThing declares Metadata and is in no auto-group.
type taggedThing struct{ id string }

// selfTagged registers metadata of its own in its constructor.
type selfTagged struct{ orderedBase }

type selfTag struct{ name string }

func newSelfTagged() *selfTagged {
	v := &selfTagged{orderedBase{"self"}}
	RegisterMetadata(v, selfTag{name: "mine"})
	return v
}

// Indexing a member must not make it a di:metadata provider: consuming that
// group would then build every member, even one whose own consumer is off.
func TestMetadataGroupDoesNotBuildIdleAutoGroupMembers(t *testing.T) {
	built := false
	var metas []MetadataValue
	app := fx.New(fx.NopLogger, App(
		If(false,
			AutoGroup[orderedThing]("ordered-things"),
			Provide(func() *idleDep { return &idleDep{} }),
		),
		Provide(func(*idleDep) *orderedA {
			built = true
			return &orderedA{orderedBase{"a"}}
		}),
		Supply(&taggedThing{id: "t"}, Metadata("t-meta")),
		Populate(&metas, MetadataGroup()),
	).Build())
	if err := app.Err(); err != nil {
		t.Fatalf("app failed: %v", err)
	}
	if built {
		t.Fatal("consuming di:metadata built an auto-group member")
	}
	if len(metas) != 1 {
		t.Fatalf("di:metadata has %d entries, want 1", len(metas))
	}
}

func TestAutoGroupMemberKeepsSelfRegisteredMetadata(t *testing.T) {
	var things []orderedThing
	app := fxtest.New(t, App(
		AutoGroup[orderedThing]("ordered-things"),
		Provide(newSelfTagged),
		Populate(&things, Group("ordered-things")),
	).Build())
	app.RequireStart().RequireStop()

	if len(things) != 1 {
		t.Fatalf("expected 1 member, got %d", len(things))
	}
	if tag, ok := FindMetadata[selfTag](things[0]); !ok || tag.name != "mine" {
		t.Fatalf("self-registered metadata lost: %v, %v", tag, ok)
	}
}

// Without Priority, di:metadata holds what it held before members were
// indexed: one entry per provider declaring Metadata, payload as declared.
func TestMetadataGroupUnchangedByAutoGroupOrder(t *testing.T) {
	var metas []MetadataValue
	app := fxtest.New(t, App(
		AutoGroup[orderedThing]("ordered-things"),
		Supply(&orderedA{orderedBase{"a"}}),
		Provide(func() *orderedB { return &orderedB{orderedBase{"b"}} }, Metadata("b-meta")),
		Supply(&taggedThing{id: "t"}, Metadata("t-meta")),
		Populate(&metas, MetadataGroup()),
	).Build())
	app.RequireStart().RequireStop()

	if len(metas) != 2 {
		t.Fatalf("di:metadata has %d entries, want the 2 declared", len(metas))
	}
	for _, mv := range metas {
		values, ok := mv.Metadata.([]any)
		if !ok || len(values) != 1 {
			t.Fatalf("unexpected di:metadata payload for %v: %#v", mv.Type, mv.Metadata)
		}
	}
}

// The order index is added next to the metadata a member already has.
func TestAutoGroupOrderIsAddedToExistingMetadata(t *testing.T) {
	var self *selfTagged
	var declared *orderedB
	app := fxtest.New(t, App(
		AutoGroup[orderedThing]("ordered-things"),
		Provide(newSelfTagged),
		Provide(func() *orderedB { return &orderedB{orderedBase{"b"}} }, Metadata("b-meta")),
		Populate(&self),
		Populate(&declared),
	).Build())
	app.RequireStart().RequireStop()

	for _, tc := range []struct {
		value any
		first any
		index int
	}{
		{self, selfTag{name: "mine"}, 0},
		{declared, "b-meta", 1},
	} {
		meta, ok := ReflectMetadata[[]any](tc.value)
		if !ok || len(meta) != 2 || meta[0] != tc.first || meta[1] != (autoGroupOrder{Index: tc.index}) {
			t.Fatalf("metadata of %T = %#v, want [%#v order %d]", tc.value, meta, tc.first, tc.index)
		}
	}
}

func switchOrderIndexes(t *testing.T, extra ...any) map[string]int {
	t.Helper()
	var things []orderedThing
	nodes := []any{
		AutoGroup[orderedThing]("ordered-things"),
		Supply(&orderedA{orderedBase{"a"}}),
		Switch(
			Case(false, Supply(&orderedB{orderedBase{"not-selected"}})),
			Case(true, Supply(&orderedC{orderedBase{"c"}})),
		),
		Supply(&orderedD{orderedBase{"d"}}),
		Populate(&things, Group("ordered-things")),
	}
	app := fxtest.New(t, App(append(nodes, extra...)...).Build())
	app.RequireStart().RequireStop()
	indexes := map[string]int{}
	for _, thing := range things {
		if index, ok := OrderIndex(thing); ok {
			indexes[thing.ID()] = index
		}
	}
	return indexes
}

// The selected branch of a Switch is numbered where the Switch is declared.
// The Priority path keeps its numbering, which skips Switch branches.
func TestAutoGroupOrderIndexesSelectedSwitchBranch(t *testing.T) {
	plain := switchOrderIndexes(t)
	if len(plain) != 3 || idsByIndex(plain) != "a,c,d" {
		t.Fatalf("indexes without priority = %v, want a,c,d in order", plain)
	}
	withPriority := switchOrderIndexes(t, Supply(&priorityMarker{id: "p"}, Priority(Normal)))
	if withPriority["a"] != 0 || withPriority["d"] != 1 {
		t.Fatalf("Priority path numbering changed: %v", withPriority)
	}
}
