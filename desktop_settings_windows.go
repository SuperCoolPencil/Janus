package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const desktopSettingsKey = `Software\Janus`

type startupMount struct {
	UUID     [16]byte
	Letter   string
	AllUsers bool
}

type desktopSettings struct {
	Startup     *startupMount
	CloseToTray bool
	UpdateTag   string
	UpdateAfter int64
}

func readDesktopSettings() (desktopSettings, error) {
	var settings desktopSettings
	key, err := registry.OpenKey(registry.CURRENT_USER, desktopSettingsKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("DesktopSettings")
	if errors.Is(err, registry.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	err = json.Unmarshal([]byte(value), &settings)
	return settings, err
}

func (settings desktopSettings) save() error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, desktopSettingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue("DesktopSettings", string(data))
}

func configureStartup(enable bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	command := `
$ErrorActionPreference = 'Stop'
$name = "Janus - $env:JANUS_STARTUP_SID"
if ($env:JANUS_STARTUP_ENABLED -eq 'true') {
    $action = New-ScheduledTaskAction -Execute $env:JANUS_STARTUP_EXE -Argument 'gui --startup'
    $trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:JANUS_STARTUP_SID
    $principal = New-ScheduledTaskPrincipal -UserId $env:JANUS_STARTUP_SID -LogonType Interactive -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
    Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
} elseif (Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $name -Confirm:$false
}
`
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(os.Environ(),
		"JANUS_STARTUP_SID="+user.User.Sid.String(),
		"JANUS_STARTUP_EXE="+exe,
		fmt.Sprintf("JANUS_STARTUP_ENABLED=%t", enable))
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not update the Janus sign-in task: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func checked(control win.HWND) bool {
	return win.SendMessage(control, win.BM_GETCHECK, 0, 0) == win.BST_CHECKED
}

func setChecked(control win.HWND, value bool) {
	state := uintptr(win.BST_UNCHECKED)
	if value {
		state = win.BST_CHECKED
	}
	win.SendMessage(control, win.BM_SETCHECK, state, 0)
}

func (ui *mountWindow) restoreStartupSelection() bool {
	saved := ui.settings.Startup
	if saved == nil {
		return false
	}
	partitionIndex, letterIndex := -1, -1
	for index, choice := range ui.choices {
		if choice.uuid == saved.UUID {
			if partitionIndex >= 0 {
				setText(ui.status, "Multiple partitions match the saved startup selection.")
				return false
			}
			partitionIndex = index
		}
	}
	for index, letter := range ui.letters {
		if letter == saved.Letter {
			letterIndex = index
			break
		}
	}
	setChecked(ui.allUsers, saved.AllUsers)
	if partitionIndex < 0 {
		setText(ui.status, "The saved startup partition is unavailable.")
		return false
	}
	win.SendMessage(ui.partitions, win.CB_SETCURSEL, uintptr(partitionIndex), 0)
	if letterIndex < 0 {
		setText(ui.status, "The saved startup drive letter is unavailable.")
		return false
	}
	win.SendMessage(ui.drives, win.CB_SETCURSEL, uintptr(letterIndex), 0)
	return true
}

func (ui *mountWindow) changeStartup() {
	enabled := checked(ui.startup)
	next := ui.settings
	next.Startup = nil
	if enabled {
		choice, letter, ok := ui.selection()
		if !ok || choice.uuid == ([16]byte{}) {
			setChecked(ui.startup, false)
			setText(ui.status, "Choose a partition and drive letter first.")
			return
		}
		next.Startup = &startupMount{choice.uuid, letter, checked(ui.allUsers)}
	}
	if err := configureStartup(enabled); err != nil {
		setChecked(ui.startup, ui.settings.Startup != nil)
		win.MessageBox(ui.window, wide(err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		return
	}
	if err := next.save(); err != nil {
		restoreErr := configureStartup(ui.settings.Startup != nil)
		setChecked(ui.startup, ui.settings.Startup != nil)
		win.MessageBox(ui.window, wide(errors.Join(err, restoreErr).Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		return
	}
	ui.settings = next
	if enabled {
		setText(ui.status, "Startup mount saved for "+next.Startup.Letter)
	} else {
		setText(ui.status, "Startup mount disabled.")
	}
}

func (ui *mountWindow) changeTraySetting() {
	next := ui.settings
	next.CloseToTray = checked(ui.trayOption)
	if err := next.save(); err != nil {
		setChecked(ui.trayOption, ui.settings.CloseToTray)
		win.MessageBox(ui.window, wide(err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		return
	}
	ui.settings = next
}
