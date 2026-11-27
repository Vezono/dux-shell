package gpupower

import (
	"os"
	"path/filepath"
	"testing"
)

func fakeDevice(t *testing.T, root, name, vendor, class, status string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, "power"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"vendor":               vendor + "\n",
		"class":                class + "\n",
		"power/runtime_status": status + "\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSuspended(t *testing.T) {
	root := t.TempDir()
	if suspended(root) {
		t.Fatal("no NVIDIA device must not count as suspended")
	}

	fakeDevice(t, root, "0000:01:00.0", nvidiaVendor, "0x030000", "suspended")
	fakeDevice(t, root, "0000:00:02.0", "0x8086", "0x030000", "active")
	fakeDevice(t, root, "0000:01:00.1", nvidiaVendor, "0x040300", "active")
	if !suspended(root) {
		t.Fatal("suspended dGPU must be skipped; other vendors and its audio function are irrelevant")
	}

	fakeDevice(t, root, "0000:01:00.0", nvidiaVendor, "0x030000", "active")
	if suspended(root) {
		t.Fatal("an active dGPU must be probed")
	}
}
