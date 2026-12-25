package sysinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindReceiver(t *testing.T) {
	dir := t.TempDir()
	add := func(name, vendor, product, text string) {
		p := filepath.Join(dir, name)
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		for f, v := range map[string]string{"idVendor": vendor, "idProduct": product, "product": text} {
			if v != "" {
				_ = os.WriteFile(filepath.Join(p, f), []byte(v+"\n"), 0o644)
			}
		}
	}
	add("1-0:1.0", "", "", "") // an interface has no numbers
	add("1-1", "0bda", "8153", "USB network card")
	if _, found, known := findReceiver(dir); found || !known {
		t.Error("a network card of the same maker is not a receiver")
	}
	add("1-2", "0ccd", "00d3", "")
	if name, found, _ := findReceiver(dir); !found || name != "RTL-SDR (0ccd:00d3)" {
		t.Errorf("got %q, %v", name, found)
	}
	if _, _, known := findReceiver(filepath.Join(dir, "absent")); known {
		t.Error("without a USB bus nothing is known")
	}
}
