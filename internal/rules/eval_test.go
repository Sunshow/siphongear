package rules

import "testing"

func TestMatchesSharedTarget(t *testing.T) {
	tests := []struct {
		name     string
		spec     TargetSpec
		siteTags []string
		want     bool
	}{
		{
			name:     "all matches untagged site",
			spec:     TargetSpec{TargetType: TargetAll},
			siteTags: nil,
			want:     true,
		},
		{
			name:     "all excludes matching tag",
			spec:     TargetSpec{TargetType: TargetAll, ExcludeTags: []string{"test"}},
			siteTags: []string{"prod", "test"},
			want:     false,
		},
		{
			name:     "tags matches intersection",
			spec:     TargetSpec{TargetType: TargetTags, TargetTags: []string{"prod", "vip"}},
			siteTags: []string{"vip"},
			want:     true,
		},
		{
			name:     "tags exclude wins over include",
			spec:     TargetSpec{TargetType: TargetTags, TargetTags: []string{"prod"}, ExcludeTags: []string{"muted"}},
			siteTags: []string{"prod", "muted"},
			want:     false,
		},
		{
			name:     "tags does not match untagged site",
			spec:     TargetSpec{TargetType: TargetTags, TargetTags: []string{"prod"}},
			siteTags: nil,
			want:     false,
		},
		{
			name:     "indicator target is not matched as shared",
			spec:     TargetSpec{TargetType: TargetIndicator, TargetIndicatorID: 10},
			siteTags: []string{"prod"},
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchesSharedTarget(tc.spec, tc.siteTags); got != tc.want {
				t.Fatalf("MatchesSharedTarget() = %v, want %v", got, tc.want)
			}
		})
	}
}
