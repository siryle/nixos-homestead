package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestReadCPUTopology(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cpus           [][3]string // package, core, online
		proc           string
		cores, threads int
	}{
		{name: "SMT siblings", cpus: [][3]string{{"0", "0", "1"}, {"0", "1", "1"}, {"0", "0", "1"}, {"0", "1", "1"}}, cores: 2, threads: 4},
		{name: "socket IDs distinguish cores", cpus: [][3]string{{"0", "0", "1"}, {"1", "0", "1"}, {"0", "0", "1"}, {"1", "0", "1"}}, cores: 2, threads: 4},
		{name: "offline excluded", cpus: [][3]string{{"0", "0", ""}, {"0", "1", "0"}, {"0", "0", "1"}}, cores: 1, threads: 2},
		{name: "missing topology remains unknown", cpus: [][3]string{{"", "", "1"}, {"", "", "1"}}, cores: 0, threads: 2},
		{name: "negative IDs remain unknown", cpus: [][3]string{{"-1", "-1", "1"}, {"-1", "-1", "1"}}, cores: 0, threads: 2},
		{name: "proc fallback", proc: "processor : 0\nphysical id : 0\ncore id : 0\n\nprocessor : 1\nphysical id : 0\ncore id : 0\n", cores: 1, threads: 2},
		{name: "proc thread count only", proc: "processor : 0\n\nprocessor : 1\n", cores: 0, threads: 2},
		{name: "empty remains unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(rel, text string) {
				p := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for i, cpu := range tc.cpus {
				base := fmt.Sprintf("sys/devices/system/cpu/cpu%d/", i)
				write(base+"topology/physical_package_id", cpu[0])
				write(base+"topology/core_id", cpu[1])
				write(base+"online", cpu[2])
			}
			write("proc/cpuinfo", tc.proc)
			cores, threads := readCPUTopology(root)
			if cores != tc.cores || threads != tc.threads {
				t.Fatalf("got %d cores/%d threads; want %d/%d", cores, threads, tc.cores, tc.threads)
			}
		})
	}
}

func TestParseCPUModel(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "x86 model name",
			in:   "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Intel(R) Core(TM) i5-13500\n",
			want: "Intel(R) Core(TM) i5-13500",
		},
		{
			name: "arm hardware fallback",
			in:   "processor\t: 0\nHardware\t: BCM2711\n",
			want: "BCM2711",
		},
		{
			name: "empty",
			in:   "",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := parseCPUModel(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCollectHardwareFromRoot(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, data string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("proc/cpuinfo", "model name : AMD Ryzen 7 5800X\n")

	// Coretemp with package + core sensors (package should win) and a non-CPU sensor
	mustWrite("sys/class/hwmon/hwmon0/name", "acpitz\n")
	mustWrite("sys/class/hwmon/hwmon0/temp1_input", "51000\n")
	mustWrite("sys/class/hwmon/hwmon1/name", "coretemp\n")
	mustWrite("sys/class/hwmon/hwmon1/temp1_label", "Core 0\n")
	mustWrite("sys/class/hwmon/hwmon1/temp1_input", "39000\n")
	mustWrite("sys/class/hwmon/hwmon1/temp2_label", "Package id 0\n")
	mustWrite("sys/class/hwmon/hwmon1/temp2_input", "43500\n")

	// Fans: one stopped, two spinning
	mustWrite("sys/class/hwmon/hwmon2/name", "nct6775\n")
	mustWrite("sys/class/hwmon/hwmon2/fan1_input", "0\n")
	mustWrite("sys/class/hwmon/hwmon2/fan1_label", "fan_idle\n")
	mustWrite("sys/class/hwmon/hwmon2/fan2_input", "1240\n")
	mustWrite("sys/class/hwmon/hwmon2/fan2_label", "CPU Fan\n")
	mustWrite("sys/class/hwmon/hwmon2/fan3_input", "910\n")

	// Physical disks + virtual loop/dm ignored
	mustWrite("sys/block/loop0/device/model", "Loopback\n")
	mustWrite("sys/block/nvme0n1/device/model", "Samsung SSD 980 PRO 1TB\n")
	mustWrite("sys/block/nvme0n1/queue/rotational", "0\n")
	mustWrite("sys/block/nvme0n1/size", "1953525168\n")
	mustWrite("sys/block/nvme0n1/device/hwmon/hwmon3/temp1_input", "38000\n")
	mustWrite("sys/block/nvme1n1/device/model", "KIOXIA-EXCERIA PLUS G3 SSD\n")
	mustWrite("sys/block/nvme1n1/queue/rotational", "0\n")
	mustWrite("sys/block/nvme1n1/size", "3907029168\n")
	mustWrite("sys/block/nvme1n1/device/hwmon0/temp1_input", "29850\n")
	mustWrite("sys/block/sda/device/model", "WDC WD80EFZZ-68BTXN0  \n")
	mustWrite("sys/block/sda/queue/rotational", "1\n")
	mustWrite("sys/block/sda/size", "15628053168\n")

	got := collectHardwareFromRoot(root)
	if got.CPUModel != "AMD Ryzen 7 5800X" {
		t.Fatalf("cpuModel = %q", got.CPUModel)
	}
	if got.CPUTempC == nil || *got.CPUTempC != 43.5 {
		t.Fatalf("cpuTempC = %v, want 43.5", got.CPUTempC)
	}
	if len(got.Fans) != 3 || got.Fans[0].Label != "CPU Fan" || got.Fans[0].RPM != 1240 {
		t.Fatalf("fans = %+v", got.Fans)
	}
	if got.Fans[1].Label != "fan3" || got.Fans[1].RPM != 910 || got.Fans[2].RPM != 0 {
		t.Fatalf("fan ordering unexpected: %+v", got.Fans)
	}
	if len(got.Disks) != 3 {
		t.Fatalf("disks = %+v, want 3", got.Disks)
	}
	if got.Disks[0].Device != "/dev/nvme0n1" || got.Disks[0].Kind != "NVMe" || got.Disks[0].SizeBytes != 1000204886016 || got.Disks[0].TempC == nil || *got.Disks[0].TempC != 38 {
		t.Fatalf("nvme0 disk = %+v", got.Disks[0])
	}
	if got.Disks[1].Device != "/dev/nvme1n1" || got.Disks[1].Kind != "NVMe" || got.Disks[1].SizeBytes != 2000398934016 || got.Disks[1].TempC == nil || *got.Disks[1].TempC != 29.85 {
		t.Fatalf("nvme1 disk = %+v", got.Disks[1])
	}
	if got.Disks[2].Device != "/dev/sda" || got.Disks[2].Model != "WDC WD80EFZZ-68BTXN0" || got.Disks[2].Kind != "HDD" || got.Disks[2].SizeBytes != 8001563222016 || got.Disks[2].TempC != nil {
		t.Fatalf("sata disk = %+v", got.Disks[2])
	}
}

func TestParseSmartctlTemp(t *testing.T) {
	if c, ok := parseSmartctlTemp([]byte(`{"temperature":{"current":34}}`)); !ok || c != 34 {
		t.Fatalf("got (%v,%v), want (34,true)", c, ok)
	}
	if _, ok := parseSmartctlTemp([]byte(`{"temperature":{"current":999}}`)); ok {
		t.Fatal("out-of-range temp should be rejected")
	}
	if _, ok := parseSmartctlTemp([]byte(`{}`)); ok {
		t.Fatal("missing temp should be rejected")
	}
}
