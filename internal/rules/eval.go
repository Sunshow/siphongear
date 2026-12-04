package rules

func Evaluate(conds []Condition, value *float64) bool {
	if len(conds) == 0 || value == nil {
		return false
	}
	for _, c := range conds {
		if c.Type != ConditionCompare {
			return false
		}
		if !compare(c.Op, *value, c.Value) {
			return false
		}
	}
	return true
}

func compare(op string, a, b float64) bool {
	switch op {
	case "lt":
		return a < b
	case "lte":
		return a <= b
	case "gt":
		return a > b
	case "gte":
		return a >= b
	case "eq":
		return a == b
	case "ne":
		return a != b
	}
	return false
}

func TagsIntersect(rule []string, card []string) bool {
	if len(rule) == 0 || len(card) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(rule))
	for _, t := range rule {
		set[t] = struct{}{}
	}
	for _, t := range card {
		if _, ok := set[t]; ok {
			return true
		}
	}
	return false
}

// TargetSpec describes the target filter of a ThresholdRule.
type TargetSpec struct {
	TargetType        string
	TargetTags        []string
	TargetIndicatorID uint
	ExcludeTags       []string
}

// MatchesSharedTarget reports whether an "all" or "tags" rule applies to a site
// carrying siteTags. Exclusion always wins.
func MatchesSharedTarget(spec TargetSpec, siteTags []string) bool {
	switch spec.TargetType {
	case TargetAll:
		// matches all sites unless excluded below
	case TargetTags:
		if !TagsIntersect(spec.TargetTags, siteTags) {
			return false
		}
	default:
		return false
	}
	if len(spec.ExcludeTags) > 0 && TagsIntersect(spec.ExcludeTags, siteTags) {
		return false
	}
	return true
}
