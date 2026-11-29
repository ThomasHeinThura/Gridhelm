package dataset

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	MaxSplitBytes  = 8 << 20
	MaxUploadBytes = 3*MaxSplitBytes + (64 << 10)
	maxManifest    = 8192
	maxLineBytes   = 64 << 10
	maxRows        = 10000
)

var (
	ErrInvalid    = errors.New("invalid dataset upload")
	ErrTooLarge   = errors.New("dataset upload exceeds its limit")
	splitNames    = [...]string{"train", "validation", "test"}
	keyPattern    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	namePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Manifest struct {
	Name   string            `json:"name"`
	Key    string            `json:"idempotency_key"`
	Splits map[string]string `json:"splits"`
}

type Split struct {
	Rows   int    `json:"rows"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type promptLocation struct {
	split string
	line  int
}

func readManifest(m *multipart.Reader) (Manifest, error) {
	var meta Manifest
	p, err := m.NextRawPart()
	if err != nil || p.FormName() != "manifest" {
		return meta, fmt.Errorf("%w: expected manifest as the first part", ErrInvalid)
	}
	if p.Header.Get("Content-Transfer-Encoding") != "" || p.FileName() != "" {
		return meta, fmt.Errorf("%w: expected a plain manifest field", ErrInvalid)
	}
	body, err := io.ReadAll(io.LimitReader(p, maxManifest+1))
	if err != nil {
		return meta, fmt.Errorf("%w: unreadable manifest", ErrInvalid)
	}
	if len(body) > maxManifest {
		return meta, ErrTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if !utf8.Valid(body) || dec.Decode(&meta) != nil || dec.Decode(&struct{}{}) != io.EOF ||
		!namePattern.MatchString(meta.Name) || !keyPattern.MatchString(meta.Key) || len(meta.Splits) != len(splitNames) {
		return meta, fmt.Errorf("%w: manifest needs a dataset name, key and three SHA-256 digests", ErrInvalid)
	}
	for _, split := range splitNames {
		if !digestPattern.MatchString(meta.Splits[split]) {
			return meta, fmt.Errorf("%w: invalid %s SHA-256", ErrInvalid, split)
		}
	}
	return meta, nil
}

func readSplit(ctx context.Context, name string, src io.Reader, sink io.Writer, seen map[[32]byte]promptLocation) (Split, error) {
	var result Split
	digest := sha256.New()
	limited := &io.LimitedReader{R: src, N: MaxSplitBytes + 1}
	reader := bufio.NewReaderSize(io.TeeReader(limited, io.MultiWriter(digest, sink)), maxLineBytes+1)
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		contents, err := reader.ReadSlice('\n')
		if limited.N == 0 {
			return result, fmt.Errorf("%w: %s split exceeds %d bytes", ErrTooLarge, name, MaxSplitBytes)
		}
		line := result.Rows + 1
		if errors.Is(err, bufio.ErrBufferFull) || len(contents) > maxLineBytes || result.Rows == maxRows && len(contents) > 0 {
			return result, fmt.Errorf("%w: %s line %d exceeds line or row limits", ErrTooLarge, name, line)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return result, err
		}
		if len(contents) > 0 {
			prompt, ok := recordPrompt(contents)
			if !ok {
				return result, fmt.Errorf("%w: %s line %d requires one UTF-8 JSON object with nonempty prompt and response strings", ErrInvalid, name, line)
			}
			key := sha256.Sum256([]byte(strings.Join(strings.Fields(norm.NFC.String(prompt)), " ")))
			if prior, exists := seen[key]; exists {
				if prior.split != name {
					return result, fmt.Errorf("%w: %s line %d overlaps %s line %d", ErrInvalid, name, line, prior.split, prior.line)
				}
			} else {
				seen[key] = promptLocation{name, line}
			}
			result.Rows++
		}
		if err == io.EOF {
			break
		}
	}
	if result.Rows == 0 {
		return result, fmt.Errorf("%w: %s split is empty", ErrInvalid, name)
	}
	result.SHA256 = hex.EncodeToString(digest.Sum(nil))
	result.Bytes = MaxSplitBytes + 1 - limited.N
	return result, nil
}

func recordPrompt(row []byte) (string, bool) {
	if !utf8.Valid(row) {
		return "", false
	}
	dec := json.NewDecoder(bytes.NewReader(row))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return "", false
	}
	var prompt, response string
	for dec.More() {
		field, err := dec.Token()
		if err != nil {
			return "", false
		}
		var dst *string
		switch {
		case field == "prompt" && prompt == "":
			dst = &prompt
		case field == "response" && response == "":
			dst = &response
		default:
			return "", false
		}
		if err := dec.Decode(dst); err != nil || strings.TrimSpace(*dst) == "" {
			return "", false
		}
	}
	end, err := dec.Token()
	return prompt, err == nil && end == json.Delim('}') && prompt != "" && response != "" && dec.Decode(&struct{}{}) == io.EOF
}
