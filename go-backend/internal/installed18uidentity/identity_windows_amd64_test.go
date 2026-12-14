//go:build windows && amd64

package installed18uidentity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompiledIdentityMatchesDescriptor(t *testing.T) {
	root := filepath.Join("..", "..", "..", "tools", "yimecore")
	load := func(name string) map[string]string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			Identity    map[string]string
			Installable bool
		}
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		if name == "18u-cn55-acceptance-product.json" && d.Installable {
			t.Fatal("preflight descriptor permits installation")
		}
		return d.Identity
	}
	chosen := load(DescriptorX64)
	if chosen["clsid"] != CLSID || chosen["profile"] != Profile || chosen["product_key"] != BrokerProduct || chosen["endpoint_family"] != BrokerFamily {
		t.Fatal("compiled identity differs from its descriptor")
	}
	old, test := load("18u-touch-product.json"), load("18u-cn55-acceptance-product.json")
	for _, k := range []string{"clsid", "profile", "product_key", "endpoint_family", "install_directory", "state_directory"} {
		if test[k] == "" || strings.EqualFold(old[k], test[k]) {
			t.Fatalf("shared or missing acceptance %s", k)
		}
	}
	if Acceptance && (chosen["frontend_pipe_prefix"] != FrontendPrefix || chosen["package_product"] != Product) {
		t.Fatal("compiled frontend/package identity differs from acceptance descriptor")
	}
	if !Acceptance && (FrontendPrefix == test["frontend_pipe_prefix"] || Product == test["package_product"]) {
		t.Fatal("shipping build adopted acceptance identity")
	}
}
