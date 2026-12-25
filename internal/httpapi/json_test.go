package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"n":2} `, 200}, {`{"n":2}  `, 413}, {"{}{}", 400}, {"{}]", 400}, {"", 400}, {" null ", 400},
		{`{"x":1}`, 422}, {`{"n":""}`, 422},
	} {
		var dst struct{ N int }
		status, err := Decode(strings.NewReader(tc.body), 8, &dst)
		if status != tc.want || (status == 200) != (err == nil) || (err == nil && dst.N != 2) {
			t.Errorf("Decode(%q) = %d, %v, %+v", tc.body, status, err, dst)
		}
	}
	if status, err := Decode(iotest.ErrReader(io.ErrUnexpectedEOF), 8, new(int)); status != 400 || err == nil {
		t.Fatalf("read error = %d, %v", status, err)
	}
}

func TestJSONContract(t *testing.T) {
	h := make(http.Header)
	if IsJSON(h) {
		t.Fatal("accepted missing media type")
	}
	h.Add("Content-Type", "Application/JSON; charset=utf-8")
	if !IsJSON(h) {
		t.Fatal("rejected JSON with charset")
	}
	h.Add("Content-Type", "text/plain")
	if IsJSON(h) {
		t.Fatal("accepted ambiguous media type")
	}
	rec := httptest.NewRecorder()
	Error(rec, 403, "forbidden", "access denied")
	var got struct {
		OK    *bool
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.OK == nil || *got.OK || got.Error.Code != "forbidden" || got.Error.Message != "access denied" ||
		rec.Code != 403 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("invalid response: %v %s", rec.Header(), rec.Body.String())
	}
}

func TestReadFeedRejectsPartialUpdates(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   io.Reader
		valid  bool
	}{
		{200, strings.NewReader("full"), true}, {206, strings.NewReader("part"), false},
		{200, strings.NewReader("extra"), false}, {200, iotest.ErrReader(io.ErrUnexpectedEOF), false},
	} {
		got, err := ReadFeed(&http.Response{StatusCode: tc.status, Body: io.NopCloser(tc.body)}, 4)
		if tc.valid && (err != nil || string(got) != "full") || !tc.valid && (err == nil || got != nil) {
			t.Errorf("ReadFeed status %d = %q, %v", tc.status, got, err)
		}
	}
}
