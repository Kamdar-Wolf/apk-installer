package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCatalogSelectionPreservesChecksAcrossCategories(t *testing.T) {
	current := []string{"a", "b"}
	ids := updateCatalogChecks(current, []string{"b", "c"}, true)
	if !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Fatalf("checked: %v", ids)
	}
	ids = updateCatalogChecks(ids, []string{"a", "c"}, false)
	if !slices.Equal(ids, []string{"b"}) {
		t.Fatalf("unchecked: %v", ids)
	}
	if got := liveCatalogIDs([]app{{ID: "b"}}, []string{"c", "b", "b"}); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("loaded preset: %v", got)
	}
}

func TestCatalogDuplicateIdentity(t *testing.T) {
	tests := []struct {
		a, b app
		same bool
	}{
		{app{Kind: wingetKind, Package: "VideoLAN.VLC"}, app{Kind: wingetKind, Package: "videolan.vlc"}, true},
		{app{Kind: localKind, Hash: strings.Repeat("a", 64)}, app{Kind: urlKind, Hash: strings.Repeat("A", 64)}, true},
		{app{Kind: urlKind, WebSource: "https://Example.org:443/releases"}, app{Kind: urlKind, WebSource: "https://example.org/releases"}, true},
		{app{Kind: urlKind, Location: "https://example.org/setup.exe?arch=x64"}, app{Kind: urlKind, Location: "https://example.org/setup.exe?arch=arm64"}, false},
		{app{Kind: urlKind}, app{Kind: urlKind}, false},
	}
	for i, tc := range tests {
		if got := sameCatalogSource(tc.a, tc.b); got != tc.same {
			t.Errorf("%d: duplicate=%v, expected %v", i, got, tc.same)
		}
	}
}
