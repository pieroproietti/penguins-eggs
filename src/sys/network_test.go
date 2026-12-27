package sys

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func writeNetTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		perm := os.FileMode(0644)
		if strings.HasPrefix(content, "#!") || strings.HasPrefix(rel, "usr/") || strings.HasPrefix(rel, "sbin/") || strings.HasPrefix(rel, "bin/") || strings.HasPrefix(rel, "etc/init.d/") {
			perm = 0755
		}
		if strings.HasSuffix(rel, ".nmconnection") {
			perm = 0600
		}
		if err := os.WriteFile(full, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIsWiredInterfaceName(t *testing.T) {
	wired := []string{
		"eth0", "eth1", "eth12", "eth0:0", "eth0.100",
		"enp0s3", "enp0s6", "enp3s0f1", "enP2p1s0",
		"ens3", "ens18", "ens33", "ens160",
		"eno1", "eno1np0", "enx525400123456", "end0", "enX0", "em1",
	}
	for _, name := range wired {
		if !IsWiredInterfaceName(name) {
			t.Errorf("IsWiredInterfaceName(%q) = false, want true", name)
		}
	}

	nonWired := []string{
		"", "lo", "en*", "eth*", "enp*", "*",
		"wlan0", "wlp2s0", "wwan0", "br0", "br-lan", "bond0",
		"docker0", "virbr0", "veth42a1", "tun0", "tap0", "wg0",
		"all-en", "all-eth",
	}
	for _, name := range nonWired {
		if IsWiredInterfaceName(name) {
			t.Errorf("IsWiredInterfaceName(%q) = true, want false", name)
		}
	}
}

func TestSanitizeNetworkConfigsOnlyTouchesExistingFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := SanitizeNetworkConfigs(root); err != nil {
		t.Fatalf("SanitizeNetworkConfigs on empty /etc failed: %v", err)
	}

	for _, absent := range []string{
		"etc/network",
		"etc/network/interfaces",
		"etc/netplan",
		"etc/NetworkManager",
		"etc/sysconfig",
	} {
		if _, err := os.Lstat(filepath.Join(root, absent)); !os.IsNotExist(err) {
			t.Errorf("SanitizeNetworkConfigs created nonexistent path %q", absent)
		}
	}
}

func TestSanitizeIfupdownInterfaces(t *testing.T) {
	root := t.TempDir()
	writeNetTestFiles(t, root, map[string]string{
		"etc/network/interfaces": `# This file describes the network interfaces available on your system
# and how to activate them. For more information, see interfaces(5).

source /etc/network/interfaces.d/*

# The loopback network interface
auto lo eth0
iface lo inet loopback

# The primary network interface
allow-hotplug enp0s6
iface enp0s6 inet dhcp

auto ens18
iface ens18 inet static
    address 192.168.122.50/24
    gateway 192.168.122.1
    hwaddress ether 52:54:00:11:22:33

iface eth0 inet dhcp
iface eth0 inet6 auto

allow-hotplug wlan0
iface wlan0 inet dhcp
    wpa-conf /etc/wpa_supplicant/wpa_supplicant.conf
`,
		"etc/network/interfaces.d/50-cloud-init": `auto enp0s6
iface enp0s6 inet dhcp
`,
		"etc/network/interfaces.d/enp0s8": `auto enp0s8
iface enp0s8 inet dhcp
`,
		"etc/network/interfaces.d/br0": `auto br0
iface br0 inet dhcp
`,
	})

	if err := SanitizeNetworkConfigs(root); err != nil {
		t.Fatalf("SanitizeNetworkConfigs: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(root, "etc/network/interfaces"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	for _, mustKeep := range []string{
		"source /etc/network/interfaces.d/*",
		"auto lo",
		"iface lo inet loopback",
		"allow-hotplug wlan0",
		"iface wlan0 inet dhcp",
		"wpa-conf /etc/wpa_supplicant/wpa_supplicant.conf",
	} {
		if !strings.Contains(got, mustKeep) {
			t.Errorf("sanitized /etc/network/interfaces missing %q:\n%s", mustKeep, got)
		}
	}

	for _, mustDrop := range []string{
		"enp0s6", "ens18", "eth0", "192.168.122.50", "52:54:00:11:22:33",
	} {
		if strings.Contains(got, mustDrop) {
			t.Errorf("sanitized /etc/network/interfaces still contains %q:\n%s", mustDrop, got)
		}
	}

	for _, removedDropIn := range []string{"50-cloud-init", "enp0s8"} {
		if _, err := os.Stat(filepath.Join(root, "etc/network/interfaces.d", removedDropIn)); !os.IsNotExist(err) {
			t.Errorf("wired-only drop-in %s should have been removed", removedDropIn)
		}
	}
	if !RegularFileExists(filepath.Join(root, "etc/network/interfaces.d/br0")) {
		t.Errorf("non-wired drop-in br0 must be preserved")
	}
}

func TestSanitizeNetplanConfigs(t *testing.T) {
	// 1. Server Netplan with hardcoded interfaces, MAC address, set-name, plus Wi-Fi
	srvRoot := t.TempDir()
	writeNetTestFiles(t, srvRoot, map[string]string{
		"etc/netplan/50-cloud-init.yaml": `network:
  version: 2
  renderer: networkd
  ethernets:
    enp0s6:
      dhcp4: true
      match:
        macaddress: 52:54:00:12:34:56
      set-name: enp0s6
    ens18:
      dhcp4: true
      macaddress: 52:54:00:aa:bb:cc
  wifis:
    wlan0:
      dhcp4: true
`,
	})

	if err := SanitizeNetworkConfigs(srvRoot); err != nil {
		t.Fatalf("SanitizeNetworkConfigs server netplan: %v", err)
	}

	raw1, err := os.ReadFile(filepath.Join(srvRoot, "etc/netplan/50-cloud-init.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	content1 := string(raw1)
	for _, forbidden := range []string{"enp0s6", "ens18", "macaddress", "set-name", "52:54:00"} {
		if strings.Contains(content1, forbidden) {
			t.Errorf("sanitized netplan YAML still contains %q:\n%s", forbidden, content1)
		}
	}

	var parsed struct {
		Network struct {
			Version   int    `yaml:"version"`
			Renderer  string `yaml:"renderer"`
			Ethernets map[string]struct {
				Match struct {
					Name       string `yaml:"name"`
					MACAddress string `yaml:"macaddress"`
				} `yaml:"match"`
				DHCP4      bool   `yaml:"dhcp4"`
				MACAddress string `yaml:"macaddress"`
			} `yaml:"ethernets"`
			Wifis map[string]any `yaml:"wifis"`
		} `yaml:"network"`
	}
	if err := yaml.Unmarshal(raw1, &parsed); err != nil {
		t.Fatalf("unmarshal sanitized netplan YAML: %v\n%s", err, content1)
	}
	if parsed.Network.Version != 2 || parsed.Network.Renderer != "networkd" {
		t.Errorf("netplan metadata altered: %+v", parsed.Network)
	}
	if _, ok := parsed.Network.Wifis["wlan0"]; !ok {
		t.Errorf("netplan wifis section was lost:\n%s", content1)
	}

	hasEnGlob, hasEthGlob := false, false
	for _, entry := range parsed.Network.Ethernets {
		if entry.Match.Name == "en*" && entry.DHCP4 {
			hasEnGlob = true
		}
		if entry.Match.Name == "eth*" && entry.DHCP4 {
			hasEthGlob = true
		}
	}
	if !hasEnGlob || !hasEthGlob {
		t.Errorf("expected generic match entries for en* and eth* with dhcp4: true, got:\n%s", content1)
	}

	// Second pass must be idempotent
	if err := SanitizeNetworkConfigs(srvRoot); err != nil {
		t.Fatalf("SanitizeNetworkConfigs second pass: %v", err)
	}
	raw2, _ := os.ReadFile(filepath.Join(srvRoot, "etc/netplan/50-cloud-init.yaml"))
	if string(raw2) != content1 {
		t.Errorf("netplan sanitization is not idempotent:\npass1:\n%s\npass2:\n%s", content1, string(raw2))
	}

	// 2. Desktop Netplan: 01-network-manager-all.yaml preserved untouched, auto-generated 90-NM-*.yaml wired profile removed
	deskRoot := t.TempDir()
	origNMAll := "# Let NetworkManager manage all devices on this system\nnetwork:\n  version: 2\n  renderer: NetworkManager\n"
	writeNetTestFiles(t, deskRoot, map[string]string{
		"etc/netplan/01-network-manager-all.yaml": origNMAll,
		"etc/netplan/90-NM-1234.yaml": `network:
  version: 2
  ethernets:
    NM-1234:
      renderer: NetworkManager
      dhcp4: true
      match:
        name: "enp0s6"
`,
	})
	if err := SanitizeNetworkConfigs(deskRoot); err != nil {
		t.Fatalf("SanitizeNetworkConfigs desktop netplan: %v", err)
	}
	gotNMAll, _ := os.ReadFile(filepath.Join(deskRoot, "etc/netplan/01-network-manager-all.yaml"))
	if string(gotNMAll) != origNMAll {
		t.Errorf("01-network-manager-all.yaml should remain untouched, got:\n%s", string(gotNMAll))
	}
	if _, err := os.Stat(filepath.Join(deskRoot, "etc/netplan/90-NM-1234.yaml")); !os.IsNotExist(err) {
		t.Errorf("wired-only 90-NM-1234.yaml should be removed when 01-network-manager-all.yaml is present")
	}
}

func TestSanitizeNetworkManagerAndSysconfigIfcfg(t *testing.T) {
	root := t.TempDir()
	writeNetTestFiles(t, root, map[string]string{
		"etc/NetworkManager/system-connections/Wired connection 1.nmconnection": `[connection]
id=Wired connection 1
uuid=11111111-2222-3333-4444-555555555555
type=802-3-ethernet
interface-name=enp0s6

[802-3-ethernet]
mac-address=52:54:00:12:34:56
cloned-mac-address=52:54:00:65:43:21

[ipv4]
method=auto
`,
		"etc/NetworkManager/system-connections/enp0s6.nmconnection": `[connection]
id=enp0s6
uuid=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee
type=ethernet
interface-name=enp0s6

[ipv4]
method=auto
`,
		"etc/NetworkManager/system-connections/host-static.nmconnection": `[connection]
id=host-static
uuid=99999999-8888-7777-6666-555555555555
type=ethernet

[ipv4]
method=manual
address1=203.0.113.10/24
`,
		"etc/NetworkManager/system-connections/HomeWiFi.nmconnection": `[connection]
id=HomeWiFi
uuid=ffffffff-1111-2222-3333-444444444444
type=wifi
interface-name=wlan0

[wifi]
ssid=MyHome
mac-address=aa:bb:cc:dd:ee:ff
`,
		"etc/sysconfig/network/ifcfg-lo":     "STARTMODE='nfsroot'\nIPADDR='127.0.0.1/8'\n",
		"etc/sysconfig/network/ifcfg-enp0s6": "BOOTPROTO='dhcp'\nSTARTMODE='auto'\nHWADDR='52:54:00:12:34:56'\n",
		"etc/sysconfig/network/ifcfg-br0":    "BOOTPROTO='dhcp'\nSTARTMODE='auto'\nHWADDR='52:54:00:99:88:77'\n",
		"etc/sysconfig/network-scripts/ifcfg-lo":    "DEVICE=lo\nIPADDR=127.0.0.1\n",
		"etc/sysconfig/network-scripts/ifcfg-ens18": "DEVICE=ens18\nBOOTPROTO=dhcp\nONBOOT=yes\nHWADDR=52:54:00:11:22:33\n",
		"etc/sysconfig/network-scripts/ifcfg-eth0":  "DEVICE=eth0\nBOOTPROTO=none\nIPADDR=10.0.0.5\n",
	})

	if err := SanitizeNetworkConfigs(root); err != nil {
		t.Fatalf("SanitizeNetworkConfigs: %v", err)
	}

	// Generic NM wired connection keeps DHCP profile with interface-name and mac-address stripped and 0600 permissions
	genericPath := filepath.Join(root, "etc/NetworkManager/system-connections/Wired connection 1.nmconnection")
	st, err := os.Stat(genericPath)
	if err != nil {
		t.Fatalf("Wired connection 1.nmconnection missing: %v", err)
	}
	if st.Mode().Perm() != 0600 {
		t.Errorf("Wired connection 1.nmconnection mode = %o, want 0600", st.Mode().Perm())
	}
	genericRaw, _ := os.ReadFile(genericPath)
	for _, stripped := range []string{"interface-name", "mac-address", "enp0s6", "52:54:00"} {
		if strings.Contains(string(genericRaw), stripped) {
			t.Errorf("generic .nmconnection still contains %q:\n%s", stripped, string(genericRaw))
		}
	}
	if !strings.Contains(string(genericRaw), "method=auto") {
		t.Errorf("generic .nmconnection lost method=auto:\n%s", string(genericRaw))
	}

	// Host-named and host-static wired NM profiles removed
	for _, gone := range []string{"enp0s6.nmconnection", "host-static.nmconnection"} {
		if _, err := os.Stat(filepath.Join(root, "etc/NetworkManager/system-connections", gone)); !os.IsNotExist(err) {
			t.Errorf("build-host wired profile %s should have been removed", gone)
		}
	}

	// Wi-Fi NM profile preserved by SanitizeNetworkConfigs
	wifiRaw, err := os.ReadFile(filepath.Join(root, "etc/NetworkManager/system-connections/HomeWiFi.nmconnection"))
	if err != nil || !strings.Contains(string(wifiRaw), "interface-name=wlan0") {
		t.Errorf("Wi-Fi profile should be untouched by SanitizeNetworkConfigs, got err=%v:\n%s", err, string(wifiRaw))
	}

	// ifcfg-lo preserved; ifcfg-enp0s6, ifcfg-ens18, ifcfg-eth0 removed; ifcfg-br0 stripped of HWADDR
	for _, keepLo := range []string{"etc/sysconfig/network/ifcfg-lo", "etc/sysconfig/network-scripts/ifcfg-lo"} {
		if !RegularFileExists(filepath.Join(root, keepLo)) {
			t.Errorf("%s must be preserved", keepLo)
		}
	}
	for _, goneIfcfg := range []string{
		"etc/sysconfig/network/ifcfg-enp0s6",
		"etc/sysconfig/network-scripts/ifcfg-ens18",
		"etc/sysconfig/network-scripts/ifcfg-eth0",
	} {
		if _, err := os.Stat(filepath.Join(root, goneIfcfg)); !os.IsNotExist(err) {
			t.Errorf("build-host wired %s should have been removed", goneIfcfg)
		}
	}
	brRaw, err := os.ReadFile(filepath.Join(root, "etc/sysconfig/network/ifcfg-br0"))
	if err != nil || strings.Contains(string(brRaw), "HWADDR") {
		t.Errorf("ifcfg-br0 should exist with HWADDR stripped, err=%v:\n%s", err, string(brRaw))
	}
}

func TestManagerCascadeOrderAndConfigurations(t *testing.T) {
	// 1. NetworkManager wins over systemd-networkd and dhcpcd when all three exist on disk (typical desktop)
	t.Run("NetworkManager-priority", func(t *testing.T) {
		root := t.TempDir()
		writeNetTestFiles(t, root, map[string]string{
			"usr/sbin/NetworkManager":                        "#!/bin/sh\n",
			"usr/lib/systemd/system/NetworkManager.service":  "[Unit]\n",
			"usr/lib/systemd/system/systemd-networkd.service": "[Unit]\n",
			"usr/sbin/dhcpcd":                                "#!/bin/sh\n",
		})
		mgr, err := EnsureGenericWiredDHCP(root)
		if err != nil || mgr != NetMgrNetworkManager {
			t.Fatalf("got (%q, %v), want (%q, nil)", mgr, err, NetMgrNetworkManager)
		}
		if RegularFileExists(filepath.Join(root, "etc/systemd/network/20-wired.network")) {
			t.Errorf("20-wired.network must NOT be created when NetworkManager is present")
		}
		if _, err := os.Lstat(filepath.Join(root, "etc/systemd/system/multi-user.target.wants/NetworkManager.service")); err != nil {
			t.Errorf("NetworkManager.service want symlink missing: %v", err)
		}
	})

	// 2. systemd-networkd (without NetworkManager): creates 20-wired.network, enables networkd (+ resolved if present), preserves resolv.conf
	t.Run("systemd-networkd-with-and-without-resolved", func(t *testing.T) {
		// 2a. Without systemd-resolved (e.g. Debian minimal/naked)
		nakedRoot := t.TempDir()
		writeNetTestFiles(t, nakedRoot, map[string]string{
			"lib/systemd/systemd":                        "#!/bin/sh\n",
			"lib/systemd/systemd-networkd":               "#!/bin/sh\n",
			"lib/systemd/system/systemd-networkd.service": "[Unit]\n",
			"lib/systemd/system/systemd-networkd.socket":  "[Socket]\n",
			"etc/resolv.conf":                            "nameserver 9.9.9.9\n",
			"etc/systemd/network/10-host-enp0s6.network": "[Match]\nName=enp0s6\n\n[Network]\nDHCP=yes\n",
		})
		if err := ConfigureWiredNetwork(nakedRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(naked): %v", err)
		}
		if got := DetectNetworkManager(nakedRoot); got != NetMgrSystemdNetworkd {
			t.Fatalf("DetectNetworkManager = %q, want %q", got, NetMgrSystemdNetworkd)
		}
		if _, err := os.Stat(filepath.Join(nakedRoot, "etc/systemd/network/10-host-enp0s6.network")); !os.IsNotExist(err) {
			t.Errorf("pinned 10-host-enp0s6.network should have been removed")
		}
		wiredNet, err := os.ReadFile(filepath.Join(nakedRoot, "etc/systemd/network/20-wired.network"))
		if err != nil {
			t.Fatalf("20-wired.network missing: %v", err)
		}
		wantINI := "[Match]\nName=en* eth*\n\n[Network]\nDHCP=yes\n"
		if string(wiredNet) != wantINI {
			t.Errorf("20-wired.network =\n%s\nwant:\n%s", string(wiredNet), wantINI)
		}
		if _, err := os.Lstat(filepath.Join(nakedRoot, "etc/systemd/system/multi-user.target.wants/systemd-networkd.service")); err != nil {
			t.Errorf("systemd-networkd.service not enabled: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(nakedRoot, "etc/systemd/system/multi-user.target.wants/eggs-networkd-resolv.path")); err != nil {
			t.Errorf("eggs-networkd-resolv.path should be enabled when systemd-resolved is absent: %v", err)
		}
		resolvAfter, _ := os.ReadFile(filepath.Join(nakedRoot, "etc/resolv.conf"))
		if string(resolvAfter) != "nameserver 9.9.9.9\n" {
			t.Errorf("existing /etc/resolv.conf was altered: %q", string(resolvAfter))
		}

		// 2b. With systemd-resolved present
		resRoot := t.TempDir()
		writeNetTestFiles(t, resRoot, map[string]string{
			"usr/lib/systemd/systemd":                        "#!/bin/sh\n",
			"usr/lib/systemd/system/systemd-networkd.service": "[Unit]\n",
			"usr/lib/systemd/system/systemd-resolved.service": "[Unit]\n",
			"etc/resolv.conf":                                "nameserver 1.1.1.1\n",
		})
		if err := ConfigureWiredNetwork(resRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(resolved): %v", err)
		}
		if _, err := os.Lstat(filepath.Join(resRoot, "etc/systemd/system/multi-user.target.wants/systemd-resolved.service")); err != nil {
			t.Errorf("systemd-resolved.service should be enabled: %v", err)
		}
		if RegularFileExists(filepath.Join(resRoot, "usr/local/sbin/eggs-networkd-resolv")) {
			t.Errorf("eggs-networkd-resolv should not be installed when systemd-resolved is present")
		}
		resolvRes, _ := os.ReadFile(filepath.Join(resRoot, "etc/resolv.conf"))
		if string(resolvRes) != "nameserver 1.1.1.1\n" {
			t.Errorf("existing /etc/resolv.conf was altered: %q", string(resolvRes))
		}
	})

	// 3. dhcpcd global enablement (systemd, OpenRC, runit) and stripping single-interface pins
	t.Run("dhcpcd-global-unpinned", func(t *testing.T) {
		// OpenRC (e.g. Artix)
		openrcRoot := t.TempDir()
		writeNetTestFiles(t, openrcRoot, map[string]string{
			"sbin/openrc-run":    "#!/bin/sh\n",
			"sbin/dhcpcd":        "#!/bin/sh\n",
			"etc/init.d/dhcpcd":  "#!/sbin/openrc-run\n",
			"etc/dhcpcd.conf":    "duid\npersistent\nallowinterfaces enp0s6\n",
			"etc/conf.d/dhcpcd":  "dhcpcd_args=\"-q enp0s6\"\n",
		})
		if err := os.MkdirAll(filepath.Join(openrcRoot, "etc/runlevels/default"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := ConfigureWiredNetwork(openrcRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(openrc dhcpcd): %v", err)
		}
		if got := DetectNetworkManager(openrcRoot); got != NetMgrDhcpcd {
			t.Fatalf("DetectNetworkManager = %q, want %q", got, NetMgrDhcpcd)
		}
		if target, err := os.Readlink(filepath.Join(openrcRoot, "etc/runlevels/default/dhcpcd")); err != nil || target != "/etc/init.d/dhcpcd" {
			t.Errorf("OpenRC dhcpcd symlink = (%q, %v)", target, err)
		}
		dhcpcdConf, _ := os.ReadFile(filepath.Join(openrcRoot, "etc/dhcpcd.conf"))
		if strings.Contains(string(dhcpcdConf), "enp0s6") || strings.Contains(string(dhcpcdConf), "allowinterfaces") {
			t.Errorf("pinned allowinterfaces not stripped from dhcpcd.conf:\n%s", string(dhcpcdConf))
		}
		confD, _ := os.ReadFile(filepath.Join(openrcRoot, "etc/conf.d/dhcpcd"))
		if strings.Contains(string(confD), "enp0s6") || !strings.Contains(string(confD), "-q") {
			t.Errorf("pinned interface not stripped from /etc/conf.d/dhcpcd:\n%s", string(confD))
		}

		// runit (e.g. Void)
		voidRoot := t.TempDir()
		writeNetTestFiles(t, voidRoot, map[string]string{
			"usr/bin/dhcpcd":     "#!/bin/sh\n",
			"etc/sv/dhcpcd/run":  "#!/bin/sh\nexec dhcpcd -B\n",
			"etc/sv/dhcpcd/conf": "OPTS=\"-M enp0s6\"\n",
		})
		if err := ConfigureWiredNetwork(voidRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(runit dhcpcd): %v", err)
		}
		if target, err := os.Readlink(filepath.Join(voidRoot, "etc/runit/runsvdir/default/dhcpcd")); err != nil || target != "/etc/sv/dhcpcd" {
			t.Errorf("runit dhcpcd symlink = (%q, %v)", target, err)
		}
		svConf, _ := os.ReadFile(filepath.Join(voidRoot, "etc/sv/dhcpcd/conf"))
		if strings.Contains(string(svConf), "enp0s6") {
			t.Errorf("pinned interface remained in /etc/sv/dhcpcd/conf:\n%s", string(svConf))
		}
	})

	// 4. Non-systemd minimal systems (OpenRC/BusyBox & SysVinit/ifupdown)
	t.Run("non-systemd-init-fallback", func(t *testing.T) {
		// 4a. OpenRC + BusyBox udhcpc (e.g. Alpine)
		alpRoot := t.TempDir()
		writeNetTestFiles(t, alpRoot, map[string]string{
			"sbin/openrc-run":        "#!/bin/sh\n",
			"bin/busybox":            "#!/bin/sh\n",
			"etc/network/interfaces": "auto lo\niface lo inet loopback\n\nauto eth0\niface eth0 inet dhcp\n",
		})
		if err := os.MkdirAll(filepath.Join(alpRoot, "etc/runlevels/default"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := ConfigureWiredNetwork(alpRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(openrc busybox): %v", err)
		}
		if got := DetectNetworkManager(alpRoot); got != NetMgrInitFallback {
			t.Fatalf("DetectNetworkManager = %q, want %q", got, NetMgrInitFallback)
		}
		ifaces, _ := os.ReadFile(filepath.Join(alpRoot, "etc/network/interfaces"))
		if strings.Contains(string(ifaces), "eth0") || !strings.Contains(string(ifaces), "iface lo inet loopback") {
			t.Errorf("unexpected /etc/network/interfaces:\n%s", string(ifaces))
		}
		if !RegularFileExists(filepath.Join(alpRoot, "usr/local/sbin/eggs-wired-dhcp")) {
			t.Errorf("usr/local/sbin/eggs-wired-dhcp not installed")
		}
		if target, err := os.Readlink(filepath.Join(alpRoot, "etc/runlevels/default/eggs-wired-dhcp")); err != nil || target != "/etc/init.d/eggs-wired-dhcp" {
			t.Errorf("OpenRC eggs-wired-dhcp symlink = (%q, %v)", target, err)
		}

		// 4b. SysVinit + ifupdown + dhclient (e.g. Devuan, even with stray /lib/systemd/system unit)
		devRoot := t.TempDir()
		writeNetTestFiles(t, devRoot, map[string]string{
			"etc/inittab":                                     "id:2:initdefault:\n",
			"sbin/dhclient":                                   "#!/bin/sh\n",
			"lib/systemd/system/systemd-networkd.service":     "[Unit]\n", // stray file without systemd binary
			"etc/network/interfaces":                          "source /etc/network/interfaces.d/*\nauto lo\niface lo inet loopback\nallow-hotplug enp0s6\niface enp0s6 inet dhcp\n",
		})
		if err := os.MkdirAll(filepath.Join(devRoot, "etc/rc2.d"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := ConfigureWiredNetwork(devRoot); err != nil {
			t.Fatalf("ConfigureWiredNetwork(sysvinit): %v", err)
		}
		if got := DetectNetworkManager(devRoot); got != NetMgrInitFallback {
			t.Fatalf("SysVinit root with stray unit must pick %q, got %q", NetMgrInitFallback, got)
		}
		if target, err := os.Readlink(filepath.Join(devRoot, "etc/rc2.d/S20eggs-wired-dhcp")); err != nil || target != "../init.d/eggs-wired-dhcp" {
			t.Errorf("SysVinit rc2.d symlink = (%q, %v)", target, err)
		}
		if !RegularFileExists(filepath.Join(devRoot, "etc/network/if-up.d/eggs-wired-dhcp")) {
			t.Errorf("if-up.d/eggs-wired-dhcp hook not installed")
		}
	})
}

func TestHelperShellScriptsSyntaxAndExecution(t *testing.T) {
	shBin, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("POSIX sh not available")
	}

	root := t.TempDir()
	writeNetTestFiles(t, root, map[string]string{
		"etc/inittab":            "id:2:initdefault:\n",
		"etc/network/interfaces": "auto lo\niface lo inet loopback\n\nauto enp9s0\niface enp9s0 inet static\n    address 10.10.10.2/24\n",
	})
	if err := installInitDHCPFallback(root); err != nil {
		t.Fatalf("installInitDHCPFallback: %v", err)
	}
	if err := installNetworkdResolvSync(root); err != nil {
		t.Fatalf("installNetworkdResolvSync: %v", err)
	}

	// 1. Validate POSIX shell syntax with `sh -n` on all generated scripts
	for _, scriptRel := range []string{
		"usr/local/sbin/eggs-wired-dhcp",
		"etc/init.d/eggs-wired-dhcp",
		"etc/network/if-up.d/eggs-wired-dhcp",
		"usr/local/sbin/eggs-networkd-resolv",
	} {
		out, err := exec.Command(shBin, "-n", filepath.Join(root, scriptRel)).CombinedOutput()
		if err != nil {
			t.Fatalf("sh -n %s failed: %v\n%s", scriptRel, err, string(out))
		}
	}

	// 2. Execute eggs-wired-dhcp against a mocked /sys/class/net tree:
	//    must skip lo, wlan0 (has /wireless), docker0, and enp9s0 (configured in interfaces),
	//    while bringing up ens18 and running udhcpc on ens18.
	fakeSysNet := filepath.Join(root, "mock-sys-net")
	writeNetTestFiles(t, fakeSysNet, map[string]string{
		"lo/type":                "772\n",
		"wlan0/type":             "1\n",
		"wlan0/wireless/status":  "0\n",
		"docker0/type":           "1\n",
		"enp9s0/type":            "1\n",
		"enp9s0/carrier":         "1\n",
		"ens18/type":             "1\n",
		"ens18/carrier":          "1\n",
	})

	fakeBin := filepath.Join(root, "mock-bin")
	logFile := filepath.Join(root, "calls.log")
	writeNetTestFiles(t, fakeBin, map[string]string{
		"ip": "#!/bin/sh\necho \"ip $*\" >> " + logFile + "\nexit 0\n",
		"udhcpc": "#!/bin/sh\necho \"udhcpc $*\" >> " + logFile + "\nexit 0\n",
	})

	cmd := exec.Command(shBin, filepath.Join(root, "usr/local/sbin/eggs-wired-dhcp"), "start")
	cmd.Env = []string{
		"PATH=" + fakeBin + ":/usr/bin:/bin",
		"EGGS_SYS_CLASS_NET=" + fakeSysNet,
		"EGGS_IFACES_FILE=" + filepath.Join(root, "etc/network/interfaces"),
		"EGGS_IFACES_DIR=" + filepath.Join(root, "etc/network/interfaces.d"),
		"EGGS_RUN_DIR=" + filepath.Join(root, "mock-run"),
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("eggs-wired-dhcp execution failed: %v\n%s", err, string(out))
	}

	callsRaw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected calls.log to be written: %v", err)
	}
	calls := string(callsRaw)
	if !strings.Contains(calls, "ip link set dev ens18 up") || !strings.Contains(calls, "udhcpc -i ens18") {
		t.Errorf("expected ens18 link up and udhcpc invocation, got:\n%s", calls)
	}
	for _, skipped := range []string{"lo", "wlan0", "docker0", "enp9s0"} {
		if strings.Contains(calls, " "+skipped) {
			t.Errorf("interface %q should have been skipped, got calls:\n%s", skipped, calls)
		}
	}

	// 3. Execute eggs-networkd-resolv: populates missing resolv.conf from lease, never overwrites custom resolv.conf
	leasesDir := filepath.Join(root, "mock-leases")
	writeNetTestFiles(t, leasesDir, map[string]string{
		"2": "ADDRESS=192.168.122.42\nDNS=192.168.122.1 1.1.1.1\nDOMAINNAME=lan\n",
	})
	resolvPath := filepath.Join(root, "etc/resolv.conf")
	resolvCmd := func() {
		c := exec.Command(shBin, filepath.Join(root, "usr/local/sbin/eggs-networkd-resolv"))
		c.Env = []string{
			"PATH=/usr/bin:/bin",
			"EGGS_RESOLV_CONF=" + resolvPath,
			"EGGS_NETWORKD_LEASES_DIR=" + leasesDir,
			"EGGS_RUN_DIR=" + filepath.Join(root, "mock-run"),
		}
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("eggs-networkd-resolv failed: %v\n%s", err, string(out))
		}
	}

	resolvCmd()
	genResolv, _ := os.ReadFile(resolvPath)
	if !strings.Contains(string(genResolv), "nameserver 192.168.122.1") || !strings.Contains(string(genResolv), "nameserver 1.1.1.1") {
		t.Errorf("generated resolv.conf missing leased DNS servers:\n%s", string(genResolv))
	}

	// Custom user-managed resolv.conf must NEVER be overwritten
	customResolv := "nameserver 8.8.4.4\n"
	if err := os.WriteFile(resolvPath, []byte(customResolv), 0644); err != nil {
		t.Fatal(err)
	}
	resolvCmd()
	afterCustom, _ := os.ReadFile(resolvPath)
	if string(afterCustom) != customResolv {
		t.Errorf("custom /etc/resolv.conf was overwritten:\n%s", string(afterCustom))
	}
}
