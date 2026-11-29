package ports

import (
	"os"
	"runtime"
	"strings"
)

var windowsCoreProcesses = map[string]string{
	"system":                    "Windows Kernel",
	"registry":                  "Windows Registry",
	"memory compression":        "Windows Memory Compression",
	"smss.exe":                  "Windows Session Manager",
	"csrss.exe":                 "Windows Runtime Subsystem",
	"wininit.exe":               "Windows Init",
	"winlogon.exe":              "Windows Logon",
	"services.exe":              "Windows Service Control",
	"lsass.exe":                 "Windows Security Authority",
	"lsaiso.exe":                "Windows Credential Guard",
	"svchost.exe":               "Windows Service Host",
	"dwm.exe":                   "Desktop Window Manager",
	"explorer.exe":              "Windows Shell",
	"sihost.exe":                "Windows Shell Infrastructure Host",
	"taskhostw.exe":             "Windows Task Host",
	"fontdrvhost.exe":           "Windows Font Driver Host",
	"spoolsv.exe":               "Windows Print Spooler",
	"wudfhost.exe":              "Windows Driver Foundation",
	"msmpeng.exe":               "Windows Defender Antimalware",
	"securityhealthservice.exe": "Windows Security Health",
	"dashost.exe":               "Windows Device Association Host",
}

var unixCoreProcesses = map[string]string{
	"systemd":          "System Init",
	"init":             "System Init",
	"launchd":          "macOS Launchd",
	"kernel_task":      "macOS Kernel",
	"windowserver":     "macOS WindowServer",
	"loginwindow":      "macOS Login Window",
	"mdnsresponder":    "macOS mDNSResponder",
	"coreaudiod":       "macOS Core Audio",
	"sshd":             "SSH Daemon",
	"dbus-daemon":      "D-Bus Message Bus",
	"dbus-broker":      "D-Bus Message Broker",
	"systemd-journald": "Systemd Journal",
	"systemd-udevd":    "Systemd Device Manager",
	"systemd-resolved": "Systemd DNS Resolver",
	"systemd-logind":   "Systemd Login Manager",
	"networkmanager":   "NetworkManager",
}

// AssessSafety determines whether terminating a process requires explicit confirmation or protection.
func AssessSafety(pid int32, procName string, accessDenied bool) (bool, string) {
	return assessSafetyForOS(runtime.GOOS, pid, procName, accessDenied)
}

func assessSafetyForOS(goos string, pid int32, procName string, accessDenied bool) (bool, string) {
	if pid <= 0 {
		return true, "System Idle Process"
	}
	if int(pid) == os.Getpid() {
		return true, "PortKill (self)"
	}

	name := strings.ToLower(strings.TrimSpace(procName))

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
	}

	if accessDenied {
		return true, "Elevated / Access Denied"
	}

	return false, ""
}
