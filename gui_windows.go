package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"github.com/supercoolpencil/janus/disk"
	"github.com/supercoolpencil/janus/ext4"
	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/windows"
)

type partitionChoice struct {
	disk, partition int
	label           string
}

func ext4Partitions() []partitionChoice {
	paths, _ := disk.EnumerateDisks()
	var choices []partitionChoice
	for _, path := range paths {
		number := physicalDiskNumber(path)
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		_, partitions, err := disk.ProbePartitions(file)
		if err == nil {
			for _, partition := range partitions {
				if partition.Type != disk.TypeLinuxData {
					continue
				}
				fs, err := ext4.NewFileSystem(disk.NewPartitionReader(file, &partition))
				if err != nil {
					continue
				}
				sb, err := fs.ReadSuperBlock()
				if err != nil {
					continue
				}
				name, _, _ := bytes.Cut(sb.S_volume_name[:], []byte{0})
				label := string(name)
				if label == "" {
					label = "ext4"
				}
				choices = append(choices, partitionChoice{number, partition.Number,
					fmt.Sprintf("%s  |  Disk %d, partition %d  |  %.1f GiB",
						label, number, partition.Number, float64(partition.ByteSize())/(1<<30))})
			}
		}
		file.Close()
	}
	return choices
}

const (
	mountButtonID = 100
	refreshID     = 101
	mountEvent    = win.WM_APP + 1
)

type mountUpdate struct {
	host *fuse.FileSystemHost
	err  error
}

type mountWindow struct {
	window, partitions, drives, allUsers, button, refresh, status win.HWND
	choices                                                       []partitionChoice
	letters                                                       []string
	updates                                                       chan mountUpdate
	host                                                          *fuse.FileSystemHost
	busy, closing                                                 bool
	letter                                                        string
}

func startDesktop() {
	// The executable also serves the CLI, so Windows starts it with a console.
	// Detach only for desktop mode, before requesting elevation or opening the window.
	freeConsole := windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole")
	freeConsole.Call()
	if err := runGUI(); err != nil {
		win.MessageBox(0, wide(err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
	}
}

func runGUI() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !windows.GetCurrentProcessToken().IsElevated() {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if !win.ShellExecute(0, wide("runas"), wide(exe), wide("gui"), nil, win.SW_SHOWNORMAL) {
			return fmt.Errorf("Janus needs administrator access to read Linux partitions")
		}
		return nil
	}

	ui := &mountWindow{updates: make(chan mountUpdate, 2)}
	instance := win.GetModuleHandle(nil)
	class := wide("JanusMountWindow")
	wc := win.WNDCLASSEX{
		CbSize:        uint32(unsafe.Sizeof(win.WNDCLASSEX{})),
		LpfnWndProc:   syscall.NewCallback(ui.windowProc),
		HInstance:     instance,
		HCursor:       win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)),
		HbrBackground: win.HBRUSH(win.COLOR_BTNFACE + 1),
		LpszClassName: class,
	}
	if win.RegisterClassEx(&wc) == 0 {
		return fmt.Errorf("could not register the Janus window")
	}
	ui.window = win.CreateWindowEx(0, class, wide("Janus"),
		win.WS_CAPTION|win.WS_SYSMENU|win.WS_MINIMIZEBOX, win.CW_USEDEFAULT, win.CW_USEDEFAULT,
		520, 290, 0, 0, instance, nil)
	if ui.window == 0 {
		return fmt.Errorf("could not open the Janus window")
	}
	ui.control("STATIC", "Linux partition", 0, 0, 20, 18, 460, 20)
	ui.partitions = ui.control("COMBOBOX", "", win.CBS_DROPDOWNLIST|win.WS_TABSTOP|win.WS_VSCROLL, 0, 20, 42, 460, 250)
	ui.control("STATIC", "Drive letter", 0, 0, 20, 80, 120, 20)
	ui.drives = ui.control("COMBOBOX", "", win.CBS_DROPDOWNLIST|win.WS_TABSTOP|win.WS_VSCROLL, 0, 20, 104, 85, 230)
	ui.allUsers = ui.control("BUTTON", "Show in File Explorer for all Windows users", win.BS_AUTOCHECKBOX|win.WS_TABSTOP, 0, 125, 104, 355, 25)
	win.SendMessage(ui.allUsers, win.BM_SETCHECK, win.BST_CHECKED, 0)
	ui.status = ui.control("STATIC", "", 0, 0, 20, 146, 460, 35)
	ui.refresh = ui.control("BUTTON", "Refresh", win.WS_TABSTOP, refreshID, 20, 195, 100, 30)
	ui.button = ui.control("BUTTON", "Mount read-only", win.WS_TABSTOP, mountButtonID, 320, 195, 160, 30)
	ui.reload("")
	win.ShowWindow(ui.window, win.SW_SHOW)
	win.SetFocus(ui.partitions)
	var message win.MSG
	for {
		switch int32(win.GetMessage(&message, 0, 0, 0)) {
		case -1:
			return fmt.Errorf("could not read Janus window messages")
		case 0:
			return nil
		}
		if !win.IsDialogMessage(ui.window, &message) {
			win.TranslateMessage(&message)
			win.DispatchMessage(&message)
		}
	}
}

func wide(text string) *uint16 {
	value, _ := windows.UTF16PtrFromString(text)
	return value
}

func setText(window win.HWND, text string) {
	win.SendMessage(window, win.WM_SETTEXT, 0, uintptr(unsafe.Pointer(wide(text))))
}

func (ui *mountWindow) control(class, caption string, style uint32, id win.HMENU, x, y, width, height int32) win.HWND {
	control := win.CreateWindowEx(0, wide(class), wide(caption), win.WS_CHILD|win.WS_VISIBLE|style,
		x, y, width, height, ui.window, id, win.GetModuleHandle(nil), nil)
	win.SendMessage(control, win.WM_SETFONT, uintptr(win.GetStockObject(win.DEFAULT_GUI_FONT)), 1)
	return control
}

func addChoice(control win.HWND, label string) {
	win.SendMessage(control, win.CB_ADDSTRING, 0, uintptr(unsafe.Pointer(wide(label))))
}

func (ui *mountWindow) reload(status string) {
	ui.choices = ext4Partitions()
	win.SendMessage(ui.partitions, win.CB_RESETCONTENT, 0, 0)
	for _, choice := range ui.choices {
		addChoice(ui.partitions, choice.label)
	}
	win.SendMessage(ui.partitions, win.CB_SETCURSEL, 0, 0)
	ui.letters = nil
	win.SendMessage(ui.drives, win.CB_RESETCONTENT, 0, 0)
	mask, err := windows.GetLogicalDrives()
	if err == nil {
		for index := uint(3); index < 26; index++ {
			if mask&(1<<index) == 0 {
				letter := fmt.Sprintf("%c:", 'A'+index)
				ui.letters = append(ui.letters, letter)
				addChoice(ui.drives, letter)
			}
		}
	}
	win.SendMessage(ui.drives, win.CB_SETCURSEL, 0, 0)
	win.EnableWindow(ui.button, len(ui.choices) > 0 && len(ui.letters) > 0)
	switch {
	case len(ui.choices) == 0:
		status = "No ext4 partitions found."
	case len(ui.letters) == 0:
		status = "No available drive letters."
	case status == "":
		status = "Ready to mount read-only."
	}
	setText(ui.status, status)
}

func (ui *mountWindow) start() {
	partition := int(win.SendMessage(ui.partitions, win.CB_GETCURSEL, 0, 0))
	drive := int(win.SendMessage(ui.drives, win.CB_GETCURSEL, 0, 0))
	if partition < 0 || partition >= len(ui.choices) || drive < 0 || drive >= len(ui.letters) {
		return
	}
	choice := ui.choices[partition]
	ui.letter = ui.letters[drive]
	target := ui.letter
	if win.SendMessage(ui.allUsers, win.BM_GETCHECK, 0, 0) == win.BST_CHECKED {
		target = allUsersMountPoint(target)
	}
	ui.busy = true
	for _, control := range []win.HWND{ui.partitions, ui.drives, ui.allUsers, ui.refresh, ui.button} {
		win.EnableWindow(control, false)
	}
	setText(ui.status, "Preparing the read-only mount…")
	post := func(update mountUpdate) {
		ui.updates <- update
		win.PostMessage(ui.window, mountEvent, 0, 0)
	}
	go func() {
		if err := runInstall(); err != nil {
			post(mountUpdate{err: err})
			return
		}
		err := mountPartition(target, choice.disk, choice.partition, func(host *fuse.FileSystemHost) {
			post(mountUpdate{host: host})
		})
		post(mountUpdate{err: err})
	}()
}

func (ui *mountWindow) unmount() {
	if ui.host.Unmount() {
		setText(ui.status, "Unmounting…")
		win.EnableWindow(ui.button, false)
	} else {
		ui.closing = false
		setText(ui.status, "Could not unmount. Close files on the drive and try again.")
	}
}

func (ui *mountWindow) windowProc(window win.HWND, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case win.WM_COMMAND:
		switch uint16(wParam) {
		case refreshID:
			ui.reload("")
		case mountButtonID:
			if ui.host != nil {
				ui.unmount()
			} else if !ui.busy {
				ui.start()
			}
		}
	case mountEvent:
		update := <-ui.updates
		ui.host = update.host
		if ui.host != nil {
			setText(ui.status, "Mounted read-only as "+ui.letter)
			setText(ui.button, "Unmount")
			win.EnableWindow(ui.button, true)
			return 0
		}
		ui.busy = false
		if ui.closing {
			win.DestroyWindow(window)
			return 0
		}
		for _, control := range []win.HWND{ui.partitions, ui.drives, ui.allUsers, ui.refresh} {
			win.EnableWindow(control, true)
		}
		setText(ui.button, "Mount read-only")
		ui.reload("Drive unmounted.")
		if update.err != nil {
			setText(ui.status, "Mount failed.")
			win.MessageBox(window, wide(update.err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		}
	case win.WM_CLOSE:
		if ui.host != nil {
			ui.closing = true
			ui.unmount()
		} else if !ui.busy {
			win.DestroyWindow(window)
		}
		return 0
	case win.WM_DESTROY:
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(window, message, wParam, lParam)
}
