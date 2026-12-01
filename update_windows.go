package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Release builds set these through the linker. Development builds skip update checks.
var releaseVersion = "dev"
var releaseEdition string

const (
	releaseRepo   = "SuperCoolPencil/Janus"
	updateID      = 104
	skipUpdateID  = 105
	laterUpdateID = 106
	updateEvent   = win.WM_APP + 4
	maxUpdateSize = 64 << 20
)

var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type releaseAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type availableUpdate struct {
	tag, url string
	asset    releaseAsset
}

type updateResult struct {
	release *availableUpdate
	err     error
	started bool
}

var updateHTTP = &http.Client{
	Timeout: 45 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := req.URL.Hostname()
		if req.URL.Scheme != "https" || len(via) >= 5 ||
			(host != "github.com" && host != "release-assets.githubusercontent.com") {
			return fmt.Errorf("unexpected GitHub download redirect")
		}
		return nil
	},
}

func isNewerRelease(current, latest string) bool {
	a, b := stableTag.FindStringSubmatch(current), stableTag.FindStringSubmatch(latest)
	if a == nil || b == nil {
		return false
	}
	for index := 1; index <= 3; index++ {
		if len(a[index]) != len(b[index]) {
			return len(b[index]) > len(a[index])
		}
		if a[index] != b[index] {
			return b[index] > a[index]
		}
	}
	return false
}

func checkForUpdate() *availableUpdate {
	if !stableTag.MatchString(releaseVersion) || (releaseEdition != "portable" && releaseEdition != "setup") {
		return nil
	}
	response, err := updateHTTP.Get("https://api.github.com/repos/" + releaseRepo + "/releases/latest")
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil
	}
	var release struct {
		Tag        string         `json:"tag_name"`
		Draft      bool           `json:"draft"`
		Prerelease bool           `json:"prerelease"`
		Assets     []releaseAsset `json:"assets"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release) != nil ||
		release.Draft || release.Prerelease || !isNewerRelease(releaseVersion, release.Tag) {
		return nil
	}
	name := "Janus-Portable-" + release.Tag + ".zip"
	if releaseEdition == "setup" {
		name = "Janus-Setup-" + release.Tag + ".exe"
	}
	for _, asset := range release.Assets {
		if asset.Name == name {
			return &availableUpdate{
				tag:   release.Tag,
				url:   "https://github.com/" + releaseRepo + "/releases/download/" + release.Tag + "/" + name,
				asset: asset,
			}
		}
	}
	return nil
}

func (update *availableUpdate) apply() error {
	digest, ok := strings.CutPrefix(update.asset.Digest, "sha256:")
	expected, err := hex.DecodeString(digest)
	if !ok || err != nil || len(expected) != sha256.Size || update.asset.Size <= 0 || update.asset.Size > maxUpdateSize {
		return fmt.Errorf("GitHub did not provide valid package verification data")
	}
	response, err := updateHTTP.Get(update.url)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub returned %s while downloading the update", response.Status)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	directory, err := os.MkdirTemp(filepath.Dir(exe), "janus-update-*")
	if err != nil {
		return err
	}
	path := filepath.Join(directory, update.asset.Name)
	started := false
	defer func() {
		if !started {
			os.RemoveAll(directory)
		}
	}()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, update.asset.Size+1))
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != update.asset.Size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), digest) {
		return fmt.Errorf("the downloaded update failed GitHub's SHA-256 check")
	}
	if releaseEdition == "portable" {
		if err := extractPortableUpdate(path, directory); err != nil {
			return err
		}
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-EncodedCommand", encodePowerShellCommand(applyUpdateCommand))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("JANUS_UPDATE_PID=%d", os.Getpid()),
		"JANUS_UPDATE_EDITION="+releaseEdition,
		"JANUS_UPDATE_EXE="+exe,
		"JANUS_UPDATE_STAGE="+directory,
		"JANUS_UPDATE_PACKAGE="+path)
	if err := cmd.Start(); err != nil {
		return err
	}
	started = true
	cmd.Process.Release()
	return nil
}

const applyUpdateCommand = `
$ErrorActionPreference = 'Stop'
$stage = $env:JANUS_UPDATE_STAGE
$exe = $env:JANUS_UPDATE_EXE
$keepStage = $false
try {
    $janus = Get-Process -Id ([int]$env:JANUS_UPDATE_PID) -ErrorAction SilentlyContinue
    if ($janus -and -not $janus.WaitForExit(30000)) { throw 'Janus did not close in time.' }
    if ($env:JANUS_UPDATE_EDITION -eq 'setup') {
        $setup = Start-Process -FilePath $env:JANUS_UPDATE_PACKAGE -ArgumentList '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART' -PassThru -Wait
        if ($setup.ExitCode -ne 0) { throw "Setup returned exit code $($setup.ExitCode)." }
    } else {
        $cli = Join-Path (Split-Path -Parent $exe) 'janus-cli.exe'
        $newCli = Join-Path $stage 'janus-cli.exe'
        $oldCli = Join-Path $stage 'janus-cli.previous'
        $hadCli = Test-Path -LiteralPath $cli
        if ($hadCli) { [IO.File]::Replace($newCli, $cli, $oldCli) }
        else { [IO.File]::Move($newCli, $cli) }
        try {
            [IO.File]::Replace((Join-Path $stage 'Janus.exe'), $exe, (Join-Path $stage 'Janus.previous'))
        } catch {
            try {
                if ($hadCli) { [IO.File]::Replace($oldCli, $cli, (Join-Path $stage 'janus-cli.failed')) }
                else { Remove-Item -LiteralPath $cli }
            } catch {
                $keepStage = $true
                throw
            }
            throw
        }
    }
    Start-Process -FilePath $exe
} catch {
    Add-Type -AssemblyName System.Windows.Forms
    $message = $_.Exception.Message
    if ($keepStage) { $message += [Environment]::NewLine + "Recovery files: $stage" }
    [void][Windows.Forms.MessageBox]::Show($message, 'Janus update failed')
} finally {
    if (-not $keepStage) { Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue }
}
`

func encodePowerShellCommand(command string) string {
	words, _ := windows.UTF16FromString(command)
	data := make([]byte, 0, 2*(len(words)-1))
	for _, word := range words[:len(words)-1] {
		data = binary.LittleEndian.AppendUint16(data, word)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func extractPortableUpdate(path, directory string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	for _, name := range []string{"Janus.exe", "janus-cli.exe"} {
		source, err := archive.Open(name)
		if err != nil {
			return err
		}
		destination, err := os.OpenFile(filepath.Join(directory, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			source.Close()
			return err
		}
		written, copyErr := io.Copy(destination, io.LimitReader(source, maxUpdateSize+1))
		closeErr := destination.Close()
		source.Close()
		if copyErr != nil || closeErr != nil || written <= 0 || written > maxUpdateSize {
			return fmt.Errorf("could not extract %s from the portable update", name)
		}
	}
	return nil
}

func (ui *mountWindow) publishUpdate(result updateResult) {
	ui.updateResults <- result
	win.PostMessage(ui.window, updateEvent, 0, 0)
}

func (ui *mountWindow) updateClicked() {
	if ui.update == nil || ui.installingUpdate || ui.startupPending {
		return
	}
	if ui.busy {
		win.MessageBox(ui.window, wide("Unmount the drive before installing the update."), wide("Janus"), win.MB_OK|win.MB_ICONINFORMATION)
		return
	}
	ui.installingUpdate = true
	ui.updateSpinner()
	win.EnableWindow(ui.updateButton, false)
	win.EnableWindow(ui.skipUpdate, false)
	win.EnableWindow(ui.laterUpdate, false)
	win.EnableWindow(ui.button, false)
	win.EnableWindow(ui.refresh, false)
	win.EnableWindow(ui.startup, false)
	setText(ui.status, "Downloading and verifying the update…")
	update := ui.update
	go func() {
		err := update.apply()
		ui.publishUpdate(updateResult{started: err == nil, err: err})
	}()
}

func (ui *mountWindow) handleUpdate() {
	result := <-ui.updateResults
	if result.release != nil {
		if ui.settings.UpdateTag == result.release.tag &&
			(ui.settings.UpdateAfter == 0 || time.Now().Unix() < ui.settings.UpdateAfter) {
			return
		}
		ui.update = result.release
		setText(ui.updateStatus, "Update available: "+ui.update.tag+". Update now?")
		ui.setUpdateVisible(true)
	}
	if result.started {
		win.DestroyWindow(ui.window)
	} else if result.err != nil {
		ui.installingUpdate = false
		ui.updateSpinner()
		win.EnableWindow(ui.updateButton, true)
		win.EnableWindow(ui.skipUpdate, true)
		win.EnableWindow(ui.laterUpdate, true)
		win.EnableWindow(ui.refresh, true)
		win.EnableWindow(ui.startup, true)
		ui.reload("Update could not be installed.")
		win.MessageBox(ui.window, wide(result.err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
	}
}

func (ui *mountWindow) setUpdateVisible(visible bool) {
	height, show := int32(348), int32(win.SW_HIDE)
	if visible {
		height, show = 420, win.SW_SHOW
	}
	for _, control := range []win.HWND{ui.updateStatus, ui.updateButton, ui.skipUpdate, ui.laterUpdate} {
		win.ShowWindow(control, show)
	}
	win.SetWindowPos(ui.window, 0, 0, 0, 520, height, win.SWP_NOMOVE|win.SWP_NOZORDER|win.SWP_NOACTIVATE)
}

func (ui *mountWindow) dismissUpdate(remind bool) {
	if ui.update == nil || ui.installingUpdate {
		return
	}
	next := ui.settings
	next.UpdateTag = ui.update.tag
	next.UpdateAfter = 0
	if remind {
		next.UpdateAfter = time.Now().Add(7 * 24 * time.Hour).Unix()
	}
	if err := next.save(); err != nil {
		win.MessageBox(ui.window, wide(err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		return
	}
	ui.settings = next
	ui.setUpdateVisible(false)
}
