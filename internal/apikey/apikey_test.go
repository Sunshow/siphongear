package apikey

import (
	"reflect"
	"testing"

	"github.com/sunshow/siphongear/internal/store/models"
)

func TestScopesLegacyDefaultAndValidation(t *testing.T) {
	legacy := &models.APIKey{Scopes: ""}
	if !HasScope(legacy, ScopeRead) {
		t.Fatal("legacy empty scopes must allow read")
	}
	if HasScope(legacy, ScopePush) {
		t.Fatal("legacy empty scopes must not allow push")
	}

	csv, err := ValidateAndFormatScopes([]string{"push", "read", "PUSH"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if csv != "push,read" {
		t.Fatalf("csv = %q, want push,read", csv)
	}
	both := &models.APIKey{Scopes: csv}
	if !HasScope(both, ScopeRead) || !HasScope(both, ScopePush) {
		t.Fatalf("expected both scopes on %q", csv)
	}

	if _, err := ValidateAndFormatScopes([]string{"admin"}); err == nil {
		t.Fatal("expected error on unknown scope")
	}
}

func TestAllowedCollectorIDs(t *testing.T) {
	unrestricted := &models.APIKey{AllowedCollectorIDs: ""}
	if !AllowsCollector(unrestricted, 1) || !AllowsCollector(unrestricted, 99) {
		t.Fatal("empty AllowedCollectorIDs should allow all collectors")
	}

	csv := FormatCollectorIDs([]uint{5, 2, 5, 0})
	if csv != "5,2" {
		t.Fatalf("csv = %q, want 5,2", csv)
	}
	got := ParseCollectorIDs(csv)
	if !reflect.DeepEqual(got, []uint{5, 2}) {
		t.Fatalf("parsed = %v, want [5 2]", got)
	}

	scoped := &models.APIKey{AllowedCollectorIDs: csv}
	if !AllowsCollector(scoped, 5) || !AllowsCollector(scoped, 2) {
		t.Fatal("expected collectors 5 and 2 to be allowed")
	}
	if AllowsCollector(scoped, 3) {
		t.Fatal("expected collector 3 to be denied")
	}
}
