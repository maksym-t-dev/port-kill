package ports

import (
	"os"
	"runtime"
	"strings"
)

var windowsCoreProcesses = map[string]string{
	"system":       "Windows Kernel",
	"smss.exe":     "Windows Session Manager",
	"csrss.exe":    "Windows Runtime Subsystem",
	"wininit.exe":  "Windows Init",
	"winlogon.exe": "Windows Logon",
	"services.exe": "Windows Service Control",
	"lsass.exe":    "Windows Security Authority",
	"svchost.exe":  "Windows Service Host",
	"dwm.exe":      "Desktop Window Manager",
	"explorer.exe": "Windows Shell",
	"spoolsv.exe":  "Windows Print Spooler",
}

var unixCoreProcesses = map[string]string{
	"systemd": "System Init",
	"init":    "System Init",
	"launchd": "macOS Launchd",
	"sshd":    "SSH Daemon",
}

// AssessSafety determines whether terminating a process requires explicit confirmation or protection.
func AssessSafety(pid int32, procName string, accessDenied bool) (bool, string) {
	if pid <= 0 {
		return true, "System Idle Process"
	}
	if int(pid) == os.Getpid() {
		return true, "PortKill (self)"
	}

	name := strings.ToLower(strings.TrimSpace(procName))

	if runtime.GOOS == "windows" {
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
