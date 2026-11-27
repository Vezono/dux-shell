package gpupower

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
)

const (
	queryTimeout = 3 * time.Second
	pciDevices   = "/sys/bus/pci/devices"
	nvidiaVendor = "0x10de"
)

type GPU struct {
	Name  string  `json:"name"`
	Watts float64 `json:"watts"`
}

type Result struct {
	Available bool  `json:"available"`
	GPUs      []GPU `json:"gpus"`
}

func HandleRequest(conn *ipc.ConnWriter, req ipc.Request) {
	switch req.Method {
	case "gpupower.nvidia":
		handleNvidia(conn, req)
	default:
		conn.RespondError(req.ID, fmt.Sprintf("unknown method: %s", req.Method))
	}
}

// Available reports whether nvidia-smi is on PATH, used to decide whether
// to advertise the gpupower capability at all.
func Available() bool {
	_, err := exec.LookPath("nvidia-smi")
	return err == nil
}

// suspended reports whether every NVIDIA display device under root is in runtime
// suspend. nvidia-smi would wake a suspended dGPU, so it must not be run then.
func suspended(root string) bool {
	found := false
	devs, _ := filepath.Glob(filepath.Join(root, "*"))
	for _, dev := range devs {
		vendor, err := os.ReadFile(filepath.Join(dev, "vendor"))
		if err != nil || strings.TrimSpace(string(vendor)) != nvidiaVendor {
			continue
		}
		class, err := os.ReadFile(filepath.Join(dev, "class"))
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(class)), "0x03") {
			continue
		}
		status, err := os.ReadFile(filepath.Join(dev, "power", "runtime_status"))
		if err != nil || strings.TrimSpace(string(status)) != "suspended" {
			return false
		}
		found = true
	}
	return found
}

func handleNvidia(conn *ipc.ConnWriter, req ipc.Request) {
	if suspended(pciDevices) {
		conn.Respond(req.ID, Result{Available: false})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,power.draw", "--format=csv,noheader,nounits").Output()
	if err != nil {
		conn.Respond(req.ID, Result{Available: false})
		return
	}

	var gpus []GPU
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ",", 2)
		if len(parts) != 2 {
			continue
		}
		watts, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err != nil {
			continue
		}
		gpus = append(gpus, GPU{
			Name:  strings.TrimSpace(parts[0]),
			Watts: watts,
		})
	}

	conn.Respond(req.ID, Result{
		Available: len(gpus) > 0,
		GPUs:      gpus,
	})
}
