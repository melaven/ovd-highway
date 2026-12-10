package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type decodeTarget struct {
	Name string `json:"name"`
	N    int    `json:"n"`
}

func TestDecodeJSONValid(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"name":"a","n":3}`))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if got.Name != "a" || got.N != 3 {
		t.Fatalf("decoded = %+v", got)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("recorder status = %d, want default 200 (no error written)", rec.Code)
	}
}

func TestDecodeJSONMalformed(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{not json`))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err == nil {
		t.Fatal("DecodeJSON accepted malformed JSON")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid JSON body") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestDecodeJSONUnknownFieldRejected(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"name":"a","n":1,"surprise":true}`))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err == nil {
		t.Fatal("DecodeJSON accepted unknown field")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDecodeJSONBodyTooLarge(t *testing.T) {
	rec := httptest.NewRecorder()
	big := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(big))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err == nil {
		t.Fatal("DecodeJSON accepted body over 1MiB limit")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDecodeJSONEmptyBody(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(""))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err == nil {
		t.Fatal("DecodeJSON accepted empty body")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDecodeJSONTrailingDataRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"garbage", `{"name":"a","n":1} trailing`},
		{"second value", `{"name":"a","n":1} {"name":"b"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(tc.body))

			var got decodeTarget
			if err := DecodeJSON(rec, req, &got); err == nil {
				t.Fatal("DecodeJSON accepted trailing data")
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestDecodeJSONTrailingWhitespaceAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{\"name\":\"a\",\"n\":1}  \n\t "))

	var got decodeTarget
	if err := DecodeJSON(rec, req, &got); err != nil {
		t.Fatalf("DecodeJSON rejected trailing whitespace: %v", err)
	}
	if got.Name != "a" || got.N != 1 {
		t.Fatalf("decoded = %+v", got)
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]string{"ok": "yes"})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["ok"] != "yes" {
		t.Fatalf("body = %q, err = %v", rec.Body.String(), err)
	}
}

func TestWriteError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusConflict, "duplicate")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "duplicate" {
		t.Fatalf("body = %q, err = %v", rec.Body.String(), err)
	}
}

func TestCORSHeadersOnNormalRequest(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := CORS(next)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Allow-Origin = %q, want *", got)
	}
}
