package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExternalModelInventory(t *testing.T) {
	body := `{"data":[{"id":"fixture"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected probe %s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()
	endpoint, err := modelsURL(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	models, err := discoverModels(t.Context(), endpoint)
	if err != nil || len(models.GetIds()) != 1 || models.Ids[0] != "fixture" {
		t.Fatalf("discovered %v: %v", models, err)
	}
	body = `{"data":[]}`
	if models, err := discoverModels(t.Context(), endpoint); err != nil || models == nil || len(models.Ids) != 0 {
		t.Fatalf("empty discovery %v: %v", models, err)
	}
	body = `{"error":"unavailable"}`
	if _, err := discoverModels(t.Context(), endpoint); err == nil {
		t.Fatal("accepted missing data")
	}
	if _, err := modelsURL("http://user:secret@example.invalid"); err == nil {
		t.Fatal("accepted embedded credentials")
	}
}
