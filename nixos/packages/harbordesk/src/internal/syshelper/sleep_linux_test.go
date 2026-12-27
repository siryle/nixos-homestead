package syshelper

import "testing"

func TestSleepAndHealth(t *testing.T) {
	for m, expected := range map[int]string{0: "0", 5: "60", 20: "240", 30: "241", 120: "244"} {
		if v, e := sleepCode(m); e != nil || v != expected {
			t.Fatal(m, v, e)
		}
	}
	if _, e := sleepCode(1); e == nil {
		t.Fatal("invalid sleep accepted")
	}
	sample := ParseSmartctlFull("/dev/sda", []byte(`{"power_cycle_count":29,"nvme_smart_health_information_log":{"data_units_written":10},"ata_smart_attributes":{"table":[{"id":197,"raw":{"value":3}}]},"ata_smart_self_test_log":{"standard":{"table":[{"lifetime_hours":20,"status":{"string":"ok"}}]}}}`), 0)
	if sample.PowerCycles == nil || *sample.PowerCycles != 29 || sample.Pending == nil || *sample.Pending != 3 || sample.Written == nil || *sample.Written != 5120000 || len(sample.Tests) != 1 {
		t.Fatalf("%+v", sample)
	}
}
