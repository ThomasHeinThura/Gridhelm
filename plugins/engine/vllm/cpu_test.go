package vllm

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

func TestCPUProfile(t *testing.T) {
	args := Args()
	if !slices.Contains(args, Image) || !slices.Contains(args, "134217728") || !slices.Contains(args, "/cache/"+Directory) {
		t.Fatal("unqualified CPU arguments")
	}
	names := map[string]bool{}
	for _, a := range Artifacts {
		digest, err := hex.DecodeString(a.SHA256)
		if err != nil || len(digest) != sha256.Size || strings.Contains(a.Name, "/") || a.Size <= 0 || names[a.Name] {
			t.Fatal("invalid artifact", a.Name)
		}
		names[a.Name] = true
	}
	if !names["model.safetensors"] || !names["tokenizer.json"] {
		t.Fatal("incomplete model")
	}
}
