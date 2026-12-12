package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
)

func runAdapt(args []string) int {
	fs := flag.NewFlagSet("adapt", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  eggs adapt")
		fmt.Println("\nAdapt the video resolution to the Virtual Machine window (VirtualBox, VMware, QEMU/KVM).")
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	fmt.Println("==> Adapting monitor resolution...")
	xrandr, err := exec.LookPath("xrandr")
	if err != nil {
		fmt.Fprintln(os.Stderr, "xrandr non trovato sul sistema (richiede sessione X11/Xwayland).")
		return 1
	}

	adapted := false
	for _, output := range []string{"Virtual-0", "Virtual-1", "Virtual-2", "Virtual-3"} {
		if exec.Command(xrandr, "--output", output, "--auto").Run() == nil {
			adapted = true
		}
	}

	if !adapted {
		fmt.Println("No virtual outputs (Virtual-0..Virtual-3) found to adapt.")
		return 0
	}

	if os.Geteuid() == 0 {
		_ = exec.Command("systemctl", "restart", "spice-vdagent").Run()
	} else {
		_ = exec.Command("pkill", "-x", "spice-vdagent").Run()
		if vd, lookErr := exec.LookPath("spice-vdagent"); lookErr == nil {
			_ = exec.Command(vd).Start()
		}
	}

	fmt.Println("==> Resolution adapted.")
	return 0
}
