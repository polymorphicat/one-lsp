package jvm

import "slices"

// Type parameters shadow classes of the same name. A simple upper bound
// supplies guaranteed members, while an unconstrained parameter does not.
func (b *builder) scalaParameters(s *symbol, n *node) {
	types := child(n, "type_parameters")
	if types == nil {
		return
	}
	var g generics
	for i := uint(0); i < types.NamedChildCount() && len(g.params) < 128; i++ {
		id := types.NamedChild(i)
		switch b.kind(id) {
		case "identifier":
		case "covariant_type_parameter", "contravariant_type_parameter":
			id = b.field(id, "name")
		default:
			continue
		}
		param := b.declare(id, id, s.owner, class, n)
		if param == nil {
			return
		}
		g.params = append(g.params, param.name)
		if bound := id.NextNamedSibling(); bound != nil && b.kind(bound) == "upper_bound" {
			if target := b.field(bound, "type"); target != nil && b.kind(target) == "type_identifier" {
				b.setScalaType(param, target)
			}
		}
	}
	if len(g.params) > 0 {
		b.setGenerics(s, g)
	}
}

// In case C(x) where C[A] extends Base[A], x may be typed from either
// C[T] or Base[T]. The base's argument order need not match the case class.
func (idx *Index) scalaResultSlot(ctor *symbol, declared string, slot, depth int) int {
	if declared == ctor.path() {
		return slot
	}
	g := ctor.file.generics[ctor]
	for i, args := range g.bases {
		if declared != "" && idx.scalaTypeIn(ctor, ctor.bases[i], depth+1) == declared {
			return slices.Index(args, g.params[slot])
		}
	}
	return -1
}

func (idx *Index) scalaPatternArgument(s, ctor *symbol, slot, depth int) string {
	values := idx.resolve(s.file, s.init, depth+1)
	if len(values) != 1 {
		return ""
	}
	value := values[0]
	result := value
	declared := idx.scalaReceiverType(value, depth+1)
	if s.init.arity() >= 0 && !value.callable() {
		result = idx.scalaApply(s.file, declared, false, s.init, depth+1)
		if result == nil {
			return ""
		}
		declared = idx.scalaReceiverType(result, depth+1)
	}
	position := idx.scalaResultSlot(ctor, declared, slot, depth+1)
	if position < 0 {
		return ""
	}
	arg := result.typeArgument(position)
	if arg == "" {
		return ""
	}
	if result != value && !slices.Contains(result.file.generics[result].params, arg) {
		owner, _ := idx.scalaOwner(result.file, result.owner, false)
		if owner == nil {
			return ""
		}
		if i := slices.Index(owner.file.generics[owner].params, arg); i >= 0 {
			if idx.scalaReceiverType(value, depth+1) != owner.path() {
				return ""
			}
			return idx.scalaTypeIn(value, value.typeArgument(i), depth+1)
		}
	}
	return idx.scalaTypeIn(result, arg, depth+1)
}
