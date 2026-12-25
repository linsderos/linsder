package sysinfo

import (
	"os"
	"path/filepath"
	"strings"
)

// receivers are the USB numbers that the RTL-SDR driver accepts (known_devices in librtlsdr.c).
const receivers = `
	0bda:2832 0bda:2838 0413:6680 0413:6f0f 0458:707f 0ccd:00a9 0ccd:00b3 0ccd:00b4
	0ccd:00b5 0ccd:00b7 0ccd:00b8 0ccd:00b9 0ccd:00c0 0ccd:00c6 0ccd:00d3 0ccd:00d7
	0ccd:00e0 1554:5020 15f4:0131 15f4:0133 185b:0620 185b:0650 185b:0680 1b80:d393
	1b80:d394 1b80:d395 1b80:d397 1b80:d398 1b80:d39d 1b80:d3a4 1b80:d3a8 1b80:d3af
	1b80:d3b0 1d19:1101 1d19:1102 1d19:1103 1d19:1104 1f4d:a803 1f4d:b803 1f4d:c803
	1f4d:d286 1f4d:d803
`

const usbDevices = "/sys/bus/usb/devices"

// FindReceiver looks for an RTL-SDR on the USB bus. known is false where the bus cannot be read,
// such as on a computer without Linux.
func FindReceiver() (name string, found, known bool) { return findReceiver(usbDevices) }

func findReceiver(dir string) (name string, found, known bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, false
	}
	for _, e := range entries {
		read := func(f string) string {
			b, _ := os.ReadFile(filepath.Join(dir, e.Name(), f))
			return strings.TrimSpace(string(b))
		}
		id := read("idVendor") + ":" + read("idProduct")
		if len(id) != 9 || !strings.Contains(receivers, id) {
			continue
		}
		if name = read("product"); name == "" {
			name = "RTL-SDR (" + id + ")"
		}
		return name, true, true
	}
	return "", false, true
}
