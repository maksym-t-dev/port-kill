// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"os"
	"path"
	"runtime"
	"strings"
)

var windowsCoreProcesses = map[string]string{
	"system":                    "Windows Kernel",
	"registry":                  "Windows Registry",
	"memory compression":        "Windows Memory Compression",
	"vmmem":                     "Windows Subsystem / Hyper-V VM Memory",
	"vmmem.exe":                 "Windows Subsystem / Hyper-V VM Memory",
	"vmmemwsl":                  "WSL2 VM Memory",
	"vmmemwsl.exe":              "WSL2 VM Memory",
	"smss.exe":                  "Windows Session Manager",
	"csrss.exe":                 "Windows Runtime Subsystem",
	"wininit.exe":               "Windows Init",
	"winlogon.exe":              "Windows Logon",
	"services.exe":              "Windows Service Control",
	"lsass.exe":                 "Windows Security Authority",
	"lsaiso.exe":                "Windows Credential Guard",
	"svchost.exe":               "Windows Service Host",
	"conhost.exe":               "Windows Console Window Host",
	"wmiprvse.exe":              "Windows WMI Provider Host",
	"audiodg.exe":               "Windows Audio Device Graph",
	"searchindexer.exe":         "Windows Search Indexer",
	"runtimebroker.exe":         "Windows Runtime Broker",
	"smartscreen.exe":           "Windows SmartScreen",
	"dllhost.exe":               "Windows COM Surrogate",
	"dwm.exe":                   "Desktop Window Manager",
	"explorer.exe":              "Windows Shell",
	"sihost.exe":                "Windows Shell Infrastructure Host",
	"taskhostw.exe":             "Windows Task Host",
	"fontdrvhost.exe":           "Windows Font Driver Host",
	"spoolsv.exe":               "Windows Print Spooler",
	"wudfhost.exe":              "Windows Driver Foundation",
	"msmpeng.exe":               "Windows Defender Antimalware",
	"nissrv.exe":                "Windows Defender Network Inspection",
	"mpdefendercoreservice.exe": "Windows Defender Core Service",
	"securityhealthservice.exe": "Windows Security Health",
	"sgrmbroker.exe":            "Windows System Guard Runtime Monitor",
	"trustedinstaller.exe":      "Windows Modules Installer",
	"tiworker.exe":              "Windows Modules Installer Worker",
	"wslservice.exe":            "WSL Service",
	"vmcompute.exe":             "Hyper-V Host Compute Service",
	"vmwp.exe":                  "Hyper-V Virtual Machine Worker",
	"dashost.exe":               "Windows Device Association Host",
}

var unixCoreProcesses = map[string]string{
	"systemd":                 "System Init",
	"init":                    "System Init",
	"launchd":                 "macOS Launchd",
	"kernel_task":             "macOS Kernel",
	"windowserver":            "macOS WindowServer",
	"loginwindow":             "macOS Login Window",
	"mdnsresponder":           "macOS mDNSResponder",
	"mdnsresponderhelper":     "macOS mDNSResponder Helper",
	"coreaudiod":              "macOS Core Audio",
	"controlcenter":           "macOS Control Center",
	"identityservicesd":       "macOS Identity Services",
	"rapportd":                "macOS Continuity / Rapport",
	"sharingd":                "macOS AirDrop & Sharing",
	"universalcontrol":        "macOS Universal Control",
	"replicatord":             "macOS Replicator Service",
	"ampdevicesagent":         "macOS Apple Devices Agent",
	"ampdevicediscoveryagent": "macOS Apple Devices Discovery",
	"apsd":                    "Apple Push Notification Service",
	"cloudd":                  "macOS iCloud Daemon",
	"cloudphotod":             "macOS iCloud Photos Daemon",
	"bird":                    "macOS iCloud Drive Daemon",
	"airplayxpchelper":        "macOS AirPlay Helper",
	"airplayd":                "macOS AirPlay Daemon",
	"mediaremoted":            "macOS Media Remote Daemon",
	"trustd":                  "macOS Trust Evaluation Agent",
	"secd":                    "macOS Security / Keychain",
	"securityd":               "macOS Security Daemon",
	"opendirectoryd":          "macOS Open Directory",
	"symptomsd":               "macOS Network Diagnostics",
	"usbmuxd":                 "macOS USB Multiplexer",
	"bluetoothd":              "macOS Bluetooth Daemon",
	"configd":                 "macOS System Configuration",
	"airportd":                "macOS Wi-Fi Daemon",
	"wifiagent":               "macOS Wi-Fi Agent",
	"nesessionmanager":        "macOS Network Extension Manager",
	"netbiosd":                "macOS NetBIOS Daemon",
	"remoted":                 "macOS Remote Device Daemon",
	"remotepairingd":          "macOS Remote Pairing Daemon",
	"finder":                  "macOS Finder",
	"dock":                    "macOS Dock",
	"systemuiserver":          "macOS SystemUIServer",
	"notificationcenter":      "macOS Notification Center",
	"usereventagent":          "macOS User Event Agent",
	"screensharingd":          "macOS Screen Sharing",
	"screensharingagent":      "macOS Screen Sharing Agent",
	"ardagent":                "macOS Remote Desktop Agent",
	"imagent":                 "macOS Messages Agent",
	"callservicesd":           "macOS Call Services",
	"avconferenced":           "macOS FaceTime / AV Conference",
	"sshd":                    "SSH Daemon",
	"dbus-daemon":             "D-Bus Message Bus",
	"dbus-broker":             "D-Bus Message Broker",
	"systemd-journald":        "Systemd Journal",
	"systemd-udevd":           "Systemd Device Manager",
	"systemd-resolved":        "Systemd DNS Resolver",
	"systemd-logind":          "Systemd Login Manager",
	"systemd-networkd":        "Systemd Network Manager",
	"tccd":                    "macOS Transparency, Consent, and Control",
	"syspolicyd":              "macOS System Policy Daemon",
	"amfid":                   "macOS Apple Mobile File Integrity",
	"endpointsecurityd":       "macOS Endpoint Security Daemon",
	"sandboxd":                "macOS Sandbox Daemon",
	"kthreadd":                "Linux Kernel Thread Daemon",
	"polkitd":                 "PolicyKit Authorization Daemon",
	"networkmanager":          "NetworkManager",
	"containerd":              "Container Runtime Daemon",
	"xorg":                    "X.Org Display Server",
	"xwayland":                "Xwayland Display Server",
	"wayland":                 "Wayland Compositor",
	"pipewire":                "PipeWire Media Server",
	"pulseaudio":              "PulseAudio Sound Server",
}

// IsContainerHostName reports whether procName is a shared container runtime host daemon
// that forwards ports for multiple containers (requires explicit confirmation rather than OS lock).
func IsContainerHostName(procName string) bool {
	base := normalizeProcName(procName)
	switch base {
	case "com.docker.backend", "com.docker.vpnkit", "wslrelay", "dockerd", "orbstack", "gvproxy", "lima", "limactl", "colima", "podman", "rootlesskit":
		return true
	default:
		return false
	}
}

// AssessSafety determines whether terminating a process requires explicit confirmation or protection.
func AssessSafety(pid int32, procName string, accessDenied bool) (bool, string) {
	return assessSafetyForOS(runtime.GOOS, pid, procName, "", accessDenied)
}

// AssessSafetyWithExe determines whether terminating a process requires protection,
// also considering the executable path (e.g. Apple SIP-protected system binaries on macOS).
func AssessSafetyWithExe(pid int32, procName, exePath string, accessDenied bool) (bool, string) {
	return assessSafetyForOS(runtime.GOOS, pid, procName, exePath, accessDenied)
}

func assessSafetyForOS(goos string, pid int32, procName, exePath string, accessDenied bool) (bool, string) {
	if pid <= 0 {
		return true, "System Idle Process"
	}
	if int(pid) == os.Getpid() {
		return true, "PortKill (self)"
	}

	name := strings.ToLower(strings.TrimSpace(procName))
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}

	if goos == "windows" {
		if pid == 4 {
			return true, "Windows Kernel (PID 4)"
		}
		if reason, ok := windowsCoreProcesses[name]; ok {
			return true, reason
		}
	} else {
		if pid == 1 {
			return true, "Init / PID 1"
		}
		if reason, ok := unixCoreProcesses[name]; ok {
			return true, reason
		}
		if goos == "darwin" {
			if reason, ok := assessDarwinSystemPath(exePath); ok {
				return true, reason
			}
		}
	}

	if accessDenied {
		return true, "Elevated / Access Denied"
	}

	return false, ""
}

func assessDarwinSystemPath(exePath string) (string, bool) {
	trimmed := strings.TrimSpace(exePath)
	if trimmed == "" {
		return "", false
	}
	p := strings.ToLower(path.Clean(trimmed))
	switch {
	case strings.HasPrefix(p, "/system/library/"),
		strings.HasPrefix(p, "/system/volumes/preboot/cryptexes/os/system/library/"),
		strings.HasPrefix(p, "/system/applications/"),
		strings.HasPrefix(p, "/system/cryptexes/"):
		return "macOS System Service", true
	case strings.HasPrefix(p, "/usr/libexec/"):
		return "macOS System Daemon", true
	case strings.HasPrefix(p, "/usr/sbin/"):
		return "macOS System Binary", true
	default:
		return "", false
	}
}
