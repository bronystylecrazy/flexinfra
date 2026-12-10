package web

import (
	"strings"
	"testing"

	"github.com/bronystylecrazy/ultrastructure/di"
	"github.com/bronystylecrazy/ultrastructure/ditest"
	"github.com/gofiber/fiber/v3"
)

type recordHandler struct {
	id    string
	order *[]string
}

func (h *recordHandler) append() {
	*h.order = append(*h.order, h.id)
}

type recordHandler1 struct{ recordHandler }
type recordHandler2 struct{ recordHandler }
type recordHandler3 struct{ recordHandler }
type recordHandler4 struct{ recordHandler }

func (h *recordHandler1) Handle(r Router) { h.append() }
func (h *recordHandler2) Handle(r Router) { h.append() }
func (h *recordHandler3) Handle(r Router) { h.append() }
func (h *recordHandler4) Handle(r Router) { h.append() }

func TestSetupHandlersPriorityOrder(t *testing.T) {
	app := fiber.New()
	var order []string

	h1 := &recordHandler1{recordHandler{id: "h1", order: &order}}
	h2 := &recordHandler2{recordHandler{id: "h2", order: &order}}
	h3 := &recordHandler3{recordHandler{id: "h3", order: &order}}
	h4 := &recordHandler4{recordHandler{id: "h4", order: &order}}

	fxApp := ditest.New(t,
		di.AutoGroup[Handler](HandlersGroupName),
		di.Supply(&FiberServer{App: app}),
		di.Provide(NewRegistryContainer),
		di.Provide(NewModuleRouter),
		di.Supply(h1),
		di.Supply(h2, Priority(Later)),
		di.Supply(h3, Priority(Earlier)),
		di.Supply(h4, Priority(Later)),
		di.Invoke(SetupHandlers),
	)
	defer fxApp.RequireStart().RequireStop()

	if len(order) != 4 {
		t.Fatalf("order length mismatch: got %d want %d", len(order), 4)
	}
	if order[0] != "h3" {
		t.Fatalf("expected earliest handler first, got %v", order)
	}
	if order[1] != "h1" {
		t.Fatalf("expected normal handler second, got %v", order)
	}
	last := map[string]bool{order[2]: true, order[3]: true}
	if !last["h2"] || !last["h4"] {
		t.Fatalf("expected later handlers at the end, got %v", order)
	}
}

// Metadata is keyed by address and never removed, and a member's order index is
// added to whatever entry its address has. So the many builds below use types
// of their own, one set per kind of metadata: a handler could otherwise land
// on a dead one's address and pick up its stale priority or order index.
type orderHandler1 struct{ recordHandler }
type orderHandler2 struct{ recordHandler }
type orderHandler3 struct{ recordHandler }
type orderHandler4 struct{ recordHandler }

func (h *orderHandler1) Handle(r Router) { h.append() }
func (h *orderHandler2) Handle(r Router) { h.append() }
func (h *orderHandler3) Handle(r Router) { h.append() }
func (h *orderHandler4) Handle(r Router) { h.append() }

// prioHandler types are the only ones given a web priority.
type prioHandler1 struct{ recordHandler }
type prioHandler2 struct{ recordHandler }
type prioHandler3 struct{ recordHandler }
type prioHandler4 struct{ recordHandler }

func (h *prioHandler1) Handle(r Router) { h.append() }
func (h *prioHandler2) Handle(r Router) { h.append() }
func (h *prioHandler3) Handle(r Router) { h.append() }
func (h *prioHandler4) Handle(r Router) { h.append() }

// buildHandlerOrder builds an app around the handler nodes and returns the
// order in which SetupHandlers ran them.
func buildHandlerOrder(t *testing.T, handlers func(order *[]string) []any) []string {
	t.Helper()
	var order []string
	nodes := []any{
		di.AutoGroup[Handler](HandlersGroupName),
		di.Supply(&FiberServer{App: fiber.New()}),
		di.Provide(NewRegistryContainer),
		di.Provide(NewModuleRouter),
	}
	nodes = append(nodes, handlers(&order)...)
	nodes = append(nodes, di.Invoke(SetupHandlers))
	ditest.New(t, nodes...).RequireStart().RequireStop()
	return order
}

// assertSameOrderEveryBuild builds the app repeatedly because dig shuffles
// value groups with a fresh seed per container: one build can pass by luck.
func assertSameOrderEveryBuild(t *testing.T, want []string, build func() []string) {
	t.Helper()
	seen := map[string]int{}
	for i := 0; i < 20; i++ {
		seen[strings.Join(build(), ",")]++
	}
	if len(seen) != 1 || seen[strings.Join(want, ",")] != 20 {
		t.Fatalf("handler order over 20 builds = %v, want %v every time", seen, want)
	}
}

func TestSetupHandlersKeepsDeclarationOrderWithoutPriority(t *testing.T) {
	assertSameOrderEveryBuild(t, []string{"h1", "h2", "h3", "h4"}, func() []string {
		return buildHandlerOrder(t, func(order *[]string) []any {
			return []any{
				di.Supply(&orderHandler1{recordHandler{id: "h1", order: order}}),
				di.Provide(func() *orderHandler2 {
					return &orderHandler2{recordHandler{id: "h2", order: order}}
				}),
				di.Supply(&orderHandler3{recordHandler{id: "h3", order: order}}),
				di.Supply(&orderHandler4{recordHandler{id: "h4", order: order}}),
			}
		})
	})
}

func TestSetupHandlersWebPriorityThenDeclarationOrder(t *testing.T) {
	assertSameOrderEveryBuild(t, []string{"h3", "h2", "h4", "h1"}, func() []string {
		return buildHandlerOrder(t, func(order *[]string) []any {
			return []any{
				di.Supply(&prioHandler1{recordHandler{id: "h1", order: order}}, Priority(Latest)),
				di.Provide(func() *prioHandler2 {
					return &prioHandler2{recordHandler{id: "h2", order: order}}
				}),
				di.Supply(&prioHandler3{recordHandler{id: "h3", order: order}}, Priority(Earliest)),
				di.Supply(&prioHandler4{recordHandler{id: "h4", order: order}}),
			}
		})
	})
}

// A handler in a Switch branch keeps its declared place, here the last.
func TestSetupHandlersOrdersSelectedSwitchBranch(t *testing.T) {
	assertSameOrderEveryBuild(t, []string{"h1", "h2", "h3", "h4"}, func() []string {
		return buildHandlerOrder(t, func(order *[]string) []any {
			return []any{
				di.Supply(&orderHandler1{recordHandler{id: "h1", order: order}}),
				di.Supply(&orderHandler2{recordHandler{id: "h2", order: order}}),
				di.Supply(&orderHandler3{recordHandler{id: "h3", order: order}}),
				di.Switch(di.Case(true, di.Supply(&orderHandler4{recordHandler{id: "h4", order: order}}))),
			}
		})
	})
}

func TestBetweenPriority(t *testing.T) {
	mid := Between(Earlier, Later)
	if mid != Normal {
		t.Fatalf("Between(Earlier, Later)=%v want %v", mid, Normal)
	}

	wide := Between(Latest, Earlier)
	if !(wide > Earlier && wide < Latest) {
		t.Fatalf("Between(Latest, Earlier)=%v want between %v and %v", wide, Earlier, Latest)
	}
}

func TestSetupHandlersWebPriorityIsIndependentFromDIPriority(t *testing.T) {
	app := fiber.New()
	var order []string

	h1 := &recordHandler1{recordHandler{id: "h1", order: &order}}
	h2 := &recordHandler2{recordHandler{id: "h2", order: &order}}
	h3 := &recordHandler3{recordHandler{id: "h3", order: &order}}

	fxApp := ditest.New(t,
		di.AutoGroup[Handler](HandlersGroupName),
		di.Supply(&FiberServer{App: app}),
		di.Provide(NewRegistryContainer),
		di.Provide(NewModuleRouter),
		di.Supply(h1, di.Priority(di.Earliest)),
		di.Supply(h2, Priority(Earlier), di.Priority(di.Latest)),
		di.Supply(h3),
		di.Invoke(SetupHandlers),
	)
	defer fxApp.RequireStart().RequireStop()

	if len(order) != 3 {
		t.Fatalf("order length mismatch: got %d want %d", len(order), 3)
	}
	if order[0] != "h2" {
		t.Fatalf("expected web-priority handler first, got %v", order)
	}
	last := map[string]bool{order[1]: true, order[2]: true}
	if !last["h1"] || !last["h3"] {
		t.Fatalf("expected remaining handlers to keep non-web priority bucket, got %v", order)
	}
}

func TestSetupHandlersWebPriorityLastWins(t *testing.T) {
	app := fiber.New()
	var order []string

	h1 := &recordHandler1{recordHandler{id: "h1", order: &order}}
	h2 := &recordHandler2{recordHandler{id: "h2", order: &order}}

	fxApp := ditest.New(t,
		di.AutoGroup[Handler](HandlersGroupName),
		di.Supply(&FiberServer{App: app}),
		di.Provide(NewRegistryContainer),
		di.Provide(NewModuleRouter),
		di.Supply(h1, Priority(Earlier), Priority(Latest)),
		di.Supply(h2),
		di.Invoke(SetupHandlers),
	)
	defer fxApp.RequireStart().RequireStop()

	want := []string{"h2", "h1"}
	if len(order) != len(want) {
		t.Fatalf("order length mismatch: got %d want %d", len(order), len(want))
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d]=%q want %q (%v)", i, order[i], want[i], order)
		}
	}
}

func TestPrioritizeReturnsCopyAndKeepsStableOrderByDefault(t *testing.T) {
	order := []string{}
	h1 := &recordHandler1{recordHandler{id: "h1", order: &order}}
	h2 := &recordHandler2{recordHandler{id: "h2", order: &order}}
	h3 := &recordHandler3{recordHandler{id: "h3", order: &order}}

	in := []Handler{h1, h2, h3}
	out := Prioritize(in)

	if len(out) != len(in) {
		t.Fatalf("length mismatch: got %d want %d", len(out), len(in))
	}
	if &out[0] == &in[0] {
		t.Fatal("Prioritize must return a copied slice")
	}
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("out[%d] changed order: got %T want %T", i, out[i], in[i])
		}
	}
}
