package di

import (
	"fmt"
	"math"
	"reflect"
	"sort"
)

type autoGroupOrder struct {
	Index int
}

// applyAutoGroupOrderMetadata numbers providers in declaration order. With
// applyAll set (the Priority path) every provider gets its number as
// autoGroupOrder Metadata. Otherwise only auto-group members get it, through
// autoGroupOrderOption, and the selected branch of a Switch is numbered too.
func applyAutoGroupOrderMetadata(nodes []Node, counter *int, applyAll bool) []Node {
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		switch v := n.(type) {
		case moduleNode:
			v.nodes = applyAutoGroupOrderMetadata(v.nodes, counter, applyAll)
			out = append(out, v)
		case optionsNode:
			v.nodes = applyAutoGroupOrderMetadata(v.nodes, counter, applyAll)
			out = append(out, v)
		case conditionalNode:
			v.nodes = applyAutoGroupOrderMetadata(v.nodes, counter, applyAll)
			out = append(out, v)
		case switchNode:
			cases := make([]caseNode, len(v.cases))
			for i, c := range v.cases {
				c.nodes = applyAutoGroupOrderMetadata(c.nodes, counter, applyAll)
				cases[i] = c
			}
			v.cases = cases
			v.defaultCase = switchDefaultNode{nodes: applyAutoGroupOrderMetadata(v.defaultCase.nodes, counter, applyAll)}
			if !applyAll {
				// Build has already reduced the Switch to its selected branch.
				// The Priority path never numbered it and still does not.
				v.selected = applyAutoGroupOrderMetadata(v.selected, counter, applyAll)
			}
			out = append(out, v)
		case provideNode:
			if opt := orderOption(v.opts, v.constructor, nil, *counter, applyAll); opt != nil {
				v.opts = append(append([]any{}, v.opts...), opt)
			}
			*counter++
			out = append(out, v)
		case supplyNode:
			if opt := orderOption(v.opts, nil, v.value, *counter, applyAll); opt != nil {
				v.opts = append(append([]any{}, v.opts...), opt)
			}
			*counter++
			out = append(out, v)
		default:
			out = append(out, n)
		}
	}
	return out
}

// orderOption returns the option that gives a provider its order index, or
// nil if it gets none.
func orderOption(opts []any, constructor, value any, index int, applyAll bool) Option {
	switch {
	case hasAutoGroupOrder(opts):
		return nil
	case applyAll:
		return Metadata(autoGroupOrder{Index: index})
	case joinsAutoGroup(opts, constructor, value):
		return autoGroupOrderOption{order: autoGroupOrder{Index: index}}
	}
	return nil
}

// autoGroupOrderOption gives an auto-group member its order index without
// Metadata: the member's wrapper adds the index to the instance's registry
// entry once built. Unlike Metadata it emits no di:metadata entry, which
// would make every member a provider of that group, and it keeps metadata
// the constructor registered itself.
type autoGroupOrderOption struct {
	order autoGroupOrder
}

func (o autoGroupOrderOption) applyBind(cfg *bindConfig) { cfg.order = &o.order }
func (o autoGroupOrderOption) applyParam(*paramConfig)   {}

// addAutoGroupOrder adds order to value's registry entry, keeping every other
// item and replacing only an earlier order. A nil order does nothing.
func addAutoGroupOrder(value any, order *autoGroupOrder) {
	if order == nil {
		return
	}
	key, ok := metadataKeyFromValue(value)
	if !ok {
		return
	}
	var merged []any
	if raw, ok := metadataRegistry.Load(key); ok {
		existing, _ := raw.([]any)
		for _, item := range existing {
			if _, isOrder := item.(autoGroupOrder); !isOrder {
				merged = append(merged, item)
			}
		}
	}
	metadataRegistry.Store(key, append(merged, *order))
}

// joinsAutoGroup reports whether a provider exports into the value group of
// an auto-group in its scope. Option errors are left for the build to report.
func joinsAutoGroup(opts []any, constructor, value any) bool {
	cfg, _, _, err := parseBindOptions(opts)
	if err != nil || len(cfg.autoGroups) == 0 {
		return false
	}
	spec, _, err := buildProvideSpec(cfg, constructor, value)
	if err != nil {
		return false
	}
	for _, exp := range spec.exports {
		if !exp.grouped {
			continue
		}
		for _, rule := range cfg.autoGroups {
			if exp.typ == rule.iface && exp.group == rule.group {
				return true
			}
		}
	}
	return false
}

func hasAutoGroupOrder(opts []any) bool {
	for _, opt := range opts {
		if m, ok := opt.(metadataAnyOption); ok {
			if _, ok := m.value.(autoGroupOrder); ok {
				return true
			}
		}
	}
	return false
}

func appendAutoGroupOrderDecorators(nodes []Node, priorityGroups map[autoGroupKey]bool) []Node {
	rules := collectAutoGroupRules(nodes)
	if len(rules) == 0 {
		return nodes
	}
	seen := map[autoGroupKey]bool{}
	out := make([]Node, 0, len(nodes)+len(rules))
	out = append(out, nodes...)
	for _, rule := range rules {
		key := autoGroupRuleKey(rule)
		if seen[key] {
			continue
		}
		if len(priorityGroups) == 0 || !priorityGroups[key] {
			continue
		}
		seen[key] = true
		out = append(out, buildAutoGroupOrderDecorator(rule))
	}
	return out
}

func collectPriorityGroups(nodes []Node) (map[autoGroupKey]bool, bool) {
	out := map[autoGroupKey]bool{}
	hasPriority := false
	var walk func([]Node)
	walk = func(items []Node) {
		for _, n := range items {
			switch v := n.(type) {
			case moduleNode:
				walk(v.nodes)
			case optionsNode:
				walk(v.nodes)
			case conditionalNode:
				walk(v.nodes)
			case switchNode:
				for _, c := range v.cases {
					walk(c.nodes)
				}
				walk(v.defaultCase.nodes)
			case provideNode:
				if hasPriorityOpt(v.opts) {
					hasPriority = true
					for _, opt := range v.opts {
						if ag, ok := opt.(autoGroupOption); ok {
							out[autoGroupRuleKey(ag.rule)] = true
						}
					}
				}
			case supplyNode:
				if hasPriorityOpt(v.opts) {
					hasPriority = true
					for _, opt := range v.opts {
						if ag, ok := opt.(autoGroupOption); ok {
							out[autoGroupRuleKey(ag.rule)] = true
						}
					}
				}
			}
		}
	}
	walk(nodes)
	return out, hasPriority
}

func hasPriorityOpt(opts []any) bool {
	for _, opt := range opts {
		if m, ok := opt.(metadataAnyOption); ok {
			if _, ok := m.value.(priorityOrder); ok {
				return true
			}
		}
	}
	return false
}

func buildAutoGroupOrderDecorator(rule autoGroupRule) Node {
	if rule.iface == nil || rule.iface.Kind() != reflect.Interface {
		return errorNode{err: fmt.Errorf(errAutoGroupInterface)}
	}
	sliceType := reflect.SliceOf(rule.iface)
	fnType := reflect.FuncOf([]reflect.Type{sliceType}, []reflect.Type{sliceType}, false)
	fn := reflect.MakeFunc(fnType, func(args []reflect.Value) []reflect.Value {
		slice := args[0]
		if slice.Len() <= 1 {
			return []reflect.Value{slice}
		}
		indices := make([]int, slice.Len())
		for i := 0; i < len(indices); i++ {
			indices[i] = i
		}
		sort.SliceStable(indices, func(i, j int) bool {
			left := slice.Index(indices[i]).Interface()
			right := slice.Index(indices[j]).Interface()
			li := autoGroupOrderIndex(left)
			ri := autoGroupOrderIndex(right)
			return li < ri
		})
		out := reflect.MakeSlice(slice.Type(), slice.Len(), slice.Len())
		for i, idx := range indices {
			out.Index(i).Set(slice.Index(idx))
		}
		return []reflect.Value{out}
	})
	return Decorate(fn.Interface(), Group(rule.group))
}

func autoGroupOrderIndex(value any) int {
	raw, ok := ReflectMetadataAny(value)
	if !ok {
		return math.MaxInt
	}
	priority := int64(math.MaxInt64)
	order := math.MaxInt
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if ord, ok := item.(priorityOrder); ok {
				priority = ord.Index
			}
		}
		for _, item := range v {
			if ord, ok := item.(autoGroupOrder); ok {
				order = ord.Index
			}
		}
	case []string:
		_ = v
	}
	if priority != int64(math.MaxInt64) {
		if order == math.MaxInt {
			return int(priority * 1_000_000)
		}
		return int(priority*1_000_000 + int64(order))
	}
	return order
}
