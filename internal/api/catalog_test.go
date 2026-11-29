package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

func TestCatalogDiscovery(t *testing.T) {
	handler := LocalResources(store.Store{}, false)
	for path, status := range map[string]int{"/v1/catalog": 200, "/v1/catalog?source=invalid": 400, "/v1/catalog/files?id=invalid&revision=main": 400, "/v1/catalog/files?id=../x&revision=" + vllm.Commit: 400} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatalf("%s: got %d", path, w.Code)
		}
		if status == 200 {
			var page catalogPage
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Models) != 2 || page.Models[0].Revision != vllm.Commit {
				t.Fatal(page)
			}
			for _, model := range page.Models {
				if model.Profile == "" || len(model.Files) == 0 || model.Files[0].Bytes <= 0 {
					t.Fatal(model)
				}
			}
		}
	}
}
