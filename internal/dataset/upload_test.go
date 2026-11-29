package dataset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodTrain = "{\"prompt\":\"Cafe\\u0301  one\",\"response\":\"A\"}\r\n"
const goodValidation = "{\"prompt\":\"second\",\"response\":\"B\"}\n"
const goodTest = "{\"prompt\":\"third\",\"response\":\"C\"}"

func testRoot(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func uploadParts(t *testing.T, train, validation, test string, extra, mismatch bool) *multipart.Reader {
	t.Helper()
	payloads := []string{train, validation, test}
	meta := Manifest{Name: "fixture", Key: "sample-key", Splits: map[string]string{}}
	for i, name := range splitNames {
		meta.Splits[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(payloads[i])))
	}
	if mismatch {
		meta.Splits["test"] = strings.Repeat("0", 64)
	}
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	encoded, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.WriteField("manifest", string(encoded)); err != nil {
		t.Fatal(err)
	}
	for i, name := range splitNames {
		if err := m.WriteField(name, payloads[i]); err != nil {
			t.Fatal(err)
		}
	}
	if extra {
		if err := m.WriteField("extra", "{}"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	return multipart.NewReader(&body, m.Boundary())
}

func TestUploadValidationAndCleanup(t *testing.T) {
	dir := testRoot(t)
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, tc := range []struct {
		name, validation, test, message string
		extra, mismatch                 bool
		err                             error
	}{
		{name: "overlap", validation: goodValidation + "{\"prompt\":\" Café\\t one \",\"response\":\"different\"}", test: goodTest, message: "validation line 2 overlaps train line 1", err: ErrInvalid},
		{name: "duplicate key", validation: goodValidation, test: "{\"prompt\":\"one\",\"prompt\":\"two\",\"response\":\"C\"}", message: "test line 1", err: ErrInvalid},
		{name: "invalid UTF-8", validation: goodValidation, test: "{\"prompt\":\"\xff\",\"response\":\"C\"}", message: "test line 1", err: ErrInvalid},
		{name: "trailing part", validation: goodValidation, test: goodTest, extra: true, message: "unexpected part", err: ErrInvalid},
		{name: "digest", validation: goodValidation, test: goodTest, mismatch: true, message: "test SHA-256", err: ErrInvalid},
		{name: "bound", validation: goodValidation, test: strings.Repeat("x", maxLineBytes+1), message: "test line 1", err: ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := a.Stage(context.Background(), uploadParts(t, goodTrain, tc.validation, tc.test, tc.extra, tc.mismatch))
			if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("stage error = %v, want %v containing %q", err, tc.err, tc.message)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != marker {
				t.Fatal("invalid upload left files", entries, err)
			}
		})
	}
}

func TestRestartKeepsPublishedVersions(t *testing.T) {
	dir := testRoot(t)
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Stage(context.Background(), uploadParts(t, goodTrain, goodValidation, goodTest, false, false))
	if err != nil {
		t.Fatal(err)
	}
	const id = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	if err := s.Publish(id); err != nil {
		t.Fatal(err)
	}
	s.Keep()
	if s.Splits["train"].Bytes != int64(len(goodTrain)) || s.Splits["train"].Rows != 1 {
		t.Fatal("incorrect raw manifest", s.Splits["train"])
	}
	if err := os.Mkdir(filepath.Join(dir, "staging-123"), 0700); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := Open(dir); err == nil {
		duplicate.Close()
		t.Fatal("opened the same artifact root twice")
	}
	a.Close()
	a, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.ClearStaging(); err != nil {
		t.Fatal(err)
	}
	f, err := a.Split(id, "train")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	contents, err := io.ReadAll(f)
	if err != nil || string(contents) != goodTrain {
		t.Fatal("original bytes did not survive restart", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "staging-123")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging was not cleared", err)
	}
}
