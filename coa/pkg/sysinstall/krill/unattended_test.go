package krill

import "testing"

func TestBuildUnattendedPlanEraseDefaultsAndCustomHostname(t *testing.T) {
	configRoot := buildFixture(t)

	plan, productName, err := BuildUnattendedPlan(UnattendedOptions{
		ConfigRoot:  configRoot,
		Fstype:      "btrfs",
		Hostname:    "colibri",
		NoCountdown: true,
	})
	if err != nil {
		t.Fatalf("BuildUnattendedPlan() unexpected error: %v", err)
	}
	if productName != "DEBIAN GNU/LINUX 13" {
		t.Errorf("productName = %q, want %q", productName, "DEBIAN GNU/LINUX 13")
	}
	if plan.Mode != "erase" {
		t.Errorf("plan.Mode = %q, want erase", plan.Mode)
	}
	if plan.FsType != "btrfs" {
		t.Errorf("plan.FsType = %q, want btrfs", plan.FsType)
	}
	if plan.Login != "artisan" {
		t.Errorf("plan.Login = %q, want artisan", plan.Login)
	}
	if plan.UserPass != UnattendedPassword || plan.RootPass != UnattendedPassword {
		t.Errorf("passwords = (%q, %q), want %q", plan.UserPass, plan.RootPass, UnattendedPassword)
	}
	if plan.Hostname != "colibri" {
		t.Errorf("plan.Hostname = %q, want colibri", plan.Hostname)
	}
}
