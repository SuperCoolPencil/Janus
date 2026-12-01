# Janus

**Open your Linux files in Windows File Explorer.** Janus mounts ext4 partitions as read-only drive letters on Windows 10 and 11 (x64).

**[Download Janus for Windows](https://github.com/SuperCoolPencil/Janus/releases/latest)**

## Install or run portable

| Download | What to do |
| --- | --- |
| **Janus-Setup** (.exe) | Run the installer to add Janus to Program Files and the Start menu. |
| **Janus-Portable** (.zip) | Extract the ZIP to a writable folder and open `Janus.exe`. |

Both editions include `Janus.exe` for the desktop and `janus-cli.exe` for the terminal. Janus needs administrator access to read physical disks. It installs WinFsp at the first mount if needed.

## Mount a partition

1. Open **Janus** and approve the Windows administrator prompt.
2. Pick an ext4 partition and an available drive letter.
3. Select **Mount read-only**, then open the drive under **This PC** in File Explorer.
4. Select **Unmount** in Janus when you’re done.

The window enables **Show in File Explorer for all Windows users** by default. Other Windows users can read the mounted files because Janus does not enforce Linux file permissions. Clear the checkbox if you want the drive letter scoped to the elevated session.

## Desktop options

Enable **Auto-mount this selection at Windows sign-in** to save the selected partition, drive letter, and visibility. Janus registers a Windows sign-in task for your account. Clear and re-enable the option to save a different selection or if you move the executable.

Enable **Close to notification area** to keep Janus and its mount running when you close the window. Click the Janus tray icon to reopen the window, or right-click it and select **Exit** to unmount and quit.

Janus checks GitHub for a newer stable release when it starts. **Yes** downloads and verifies the matching package, replaces the app, and reopens Janus. Unmount before applying an update. **No** skips that version and **Remind me later (1 week)** offers it again on the next launch after a week.

## Command-line usage

Open Command Prompt or PowerShell as **Administrator** for raw disk access. Run `janus-cli.exe install` to install WinFsp if needed.

### 1. List Available Disks
Find the physical disk containing your Linux partition:
```cmd
janus-cli.exe devices
```
*Note the Disk number and Partition number.*

### 2. List Partitions on a Disk
To inspect the partitions on a specific disk (e.g., Disk 0):
```cmd
janus-cli.exe \\.\PhysicalDrive0
```

### 3. Mount the Partition
Mount the desired partition to a drive letter (e.g., `G:`). 
For example, to mount Partition 1 on Disk 0 to drive `G:`:
```cmd
janus-cli.exe mount --all-users G: 0 1
```

Use `--all-users` to show the drive in regular File Explorer. Omit it to scope the drive letter to the elevated session. Keep the terminal open and press `Ctrl+C` to unmount.

## Architecture

*   **`ext4`:** A pure Go implementation of an ext4 reader. It parses the superblock, block group descriptors, inode tables, and extent trees directly from raw bytes.
*   **`disk`:** Interacts with the Windows storage subsystem to enumerate physical drives and read partition tables.
*   **`mount`:** Translates ext4 concepts into FUSE operations using `cgofuse`.
*   **WinFsp:** The Windows kernel driver that exposes the FUSE filesystem to the Windows I/O manager.

## Limitations

*   **Read-only:** You can browse and copy files out of the mounted drive.
*   **Case Sensitivity:** Ext4 is case-sensitive, while Windows is generally case-insensitive. Janus exposes the raw names. Applications that expect case-insensitivity might behave unpredictably if multiple files differ only by case.
*   **Permissions:** Unix permissions are ignored. All files are presented as readable to ensure compatibility with Windows Explorer.
