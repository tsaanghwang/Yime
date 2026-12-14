package keyboardlab

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/tsaanghwang/Yime/go-backend/internal/asciicodemode"
)

func TestCNPhase1LoadsPinnedModelAndKeepsRouteOptIn(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	m, err := loadCNPhase1(root, codemode.LayoutProjectionSHA256)
	if err != nil {
		t.Fatal(err)
	}
	if m.Codes["M06"] != "u" || m.Codes["R18"] != "+" || len(m.Codes) != 75 {
		t.Fatalf("unexpected CN projection")
	}
	if _, err = loadCNPhase1(root, "wrong-layout"); err == nil {
		t.Fatal("model accepted a different runtime projection")
	}
	app := &lab{origin: "http://127.0.0.1:5300", staticRoot: filepath.Join(root, "prototypes", "touch-terminal")}
	req := httptest.NewRequest(http.MethodGet, app.origin+"/cn-phase1/model.json", nil)
	req.RemoteAddr = "127.0.0.1:6000"
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("default lab exposed opt-in route: %d", w.Code)
	}
	app.phase1 = m
	w = httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("CN model route: %d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, app.origin+"/cn-phase1/extra", nil)
	req.RemoteAddr = "127.0.0.1:6000"
	w = httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unexpected file served: %d", w.Code)
	}
}

func TestCNPhase1DigestOnlyAllowsCheckoutLineEndings(t *testing.T) {
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("a\r\nb\r\n")))
	if !matchesPhase1Digest([]byte("a\nb\n"), want) {
		t.Fatal("checkout line ending changes rejected")
	}
	if matchesPhase1Digest([]byte("a\nb \n"), want) {
		t.Fatal("different contents accepted")
	}
}
