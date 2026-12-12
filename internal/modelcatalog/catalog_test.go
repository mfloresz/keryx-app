package modelcatalog

import "testing"

func TestProvidersReturnsDeepCopies(t *testing.T) {
	providers := Providers()
	if len(providers) == 0 {
		t.Fatal("Providers() is empty")
	}
	// Mutating the returned catalog must not corrupt the shared one.
	providers[0].Models[0].DisplayName = "MUTATED"
	providers[0].ID = "mutated"

	got, ok := ProviderByID("opencode-go")
	if !ok {
		t.Fatal("ProviderByID(opencode-go) not found")
	}
	if got.ID != "opencode-go" {
		t.Errorf("catalog ID = %q, want opencode-go (mutation leaked)", got.ID)
	}
	if len(got.Models) == 0 || got.Models[0].DisplayName == "MUTATED" {
		t.Errorf("catalog model mutated through Providers() copy: %+v", got.Models)
	}
}

func TestProviderByIDUnknown(t *testing.T) {
	if _, ok := ProviderByID("no-such-provider"); ok {
		t.Errorf("ProviderByID(no-such-provider) = true, want false")
	}
}

func TestModelCatalogCoversProviders(t *testing.T) {
	want := 0
	for _, p := range Providers() {
		want += len(p.Models)
	}
	if got := len(ModelCatalog()); got != want {
		t.Errorf("len(ModelCatalog()) = %d, want %d", got, want)
	}
}
