# Installing, running and publishing

## Windows
Download `slidemix-<version>-windows.exe` and run it. It is not
code-signed, so SmartScreen warns on first run (More info → Run anyway).
Settings/logs: `%AppData%\SlideMix`.

## Linux (general)
```bash
chmod +x slidemix-*-linux && ./slidemix-*-linux -install
```
Installs to `~/.local/bin` (or `$XDG_BIN_HOME`), an app-menu entry with
absolute `Exec`/`Icon` paths and the embedded icon; `-uninstall` reverses it. The user must be
in `dialout` (`uucp` on Arch) to read serial ports. Settings/logs:
`~/.config/slidemix`. `slidemix -verbose` for debug logs, `-version`.

## Bazzite (Fedora Atomic, the maintainer's system)
- Runs from the home folder; no `rpm-ostree` layering needed.
- **dialout group** – plain `usermod` doesn't work because the group lives in
  read-only `/usr/lib/group` (Bazzite docs: Advanced → Adding User to a Group):
  ```bash
  sudo cp /etc/group /etc/group.bak
  grep -E '^dialout:' /usr/lib/group | sudo tee -a /etc/group
  sudo usermod -aG dialout "$USER"
  ```
  Reboot, then check `groups`. No `ujust` recipe for this was found.
  `slidemix -install` detects `/run/ostree-booted` and prints the extra
  `/usr/lib/group` → `/etc/group` step (not tried on a real Bazzite install).
- Building on Bazzite: use distrobox with a Fedora toolbox matching the host
  (`registry.fedoraproject.org/fedora-toolbox:$(rpm -E %fedora)`), install
  `golang gcc pkgconf-pkg-config mesa-libGL-devel libXcursor-devel
  libXrandr-devel libXinerama-devel libXi-devel libXxf86vm-devel
  wayland-devel libxkbcommon-devel wayland-protocols-devel`, then
  `GOTOOLCHAIN=auto go build -o slidemix ./cmd/slidemix`. This list built and
  ran the app in the `fedora-box` distrobox (Fedora, Dec 2026); for
  `check.sh` add `mingw64-gcc`, and for screenshots
  `xorg-x11-server-Xvfb xdotool ImageMagick`. Fedora's `golang` was 1.26:
  `GOTOOLCHAIN=auto` fetches 1.27.5 for builds, but govulncheck then fails to
  load packages ("generic method requires go1.27"); put the downloaded
  toolchain first on `PATH`
  (`~/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin`).
- Audio goes through pipewire-pulse (tested only against PulseAudio).
- KDE edition has a tray; GNOME edition may not. Autostart: KDE System
  Settings → Autostart, or copy `~/.local/share/applications/slidemix.desktop` (written by `-install`) to `~/.config/autostart/`.

## Pushing to GitHub
1. Create an **empty** repo on GitHub (no README/license/.gitignore).
2. SSH key: `ssh-keygen -t ed25519`, add the `.pub` in GitHub → Settings →
   SSH and GPG keys, test `ssh -T git@github.com`.
   - Custom key file name: add to `~/.ssh/config`
     ```
     Host github.com
         HostName github.com
         User git
         IdentityFile ~/.ssh/<name>
         IdentitiesOnly yes
     ```
     and `chmod 700 ~/.ssh; chmod 600 ~/.ssh/config ~/.ssh/<name>`. A bare
     name typed at the `ssh-keygen` prompt saves the key in the current
     directory, not `~/.ssh`. Per-repo alternative:
     `git config core.sshCommand "ssh -i ~/.ssh/<name> -o IdentitiesOnly=yes"`.
   - HTTPS tokens need the `workflow` scope to push workflow files.
3. `git remote add origin git@github.com:<user>/<repo>.git && git push -u origin main`
4. Repo settings and first tag: see `ci-release.md`.

Rewriting the placeholder author on all commits:
`git rebase -r --root --exec "git commit --amend --no-edit --reset-author"`.

## "the receiving end does not support this repository's hash algorithm"
The local repo is SHA-256 (`git rev-parse --show-object-format`). It can't be
converted in place (`git init --object-format=sha1` refuses; editing
`extensions.objectformat` breaks the repo). Convert by copying history –
tested: commits, authors, dates, tags and files preserved, only IDs change:
```bash
git init --object-format=sha1 -b main ~/slidemix-sha1
cd ~/slidemix && git fast-export --all | (cd ~/slidemix-sha1 && git fast-import)
cd ~/slidemix-sha1 && git checkout main && git rev-parse --show-object-format
```
Then re-add the remote (and any `core.sshCommand`) in the new folder.
Prevent it: `git config --global init.defaultObjectFormat sha1`.
GitHub's SHA-256 support was reported as a new public preview in Dec 2026
(unconfirmed by official docs at the time); a repo's format can't be changed
after creation either way. Keep this project on SHA-1.
