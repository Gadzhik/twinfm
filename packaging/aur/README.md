# AUR package

`twinfm-git` builds TwinFM from the latest source on GitHub.

Build and install it here:

```sh
cd packaging/aur/twinfm-git
makepkg -si
```

To publish it on the AUR (once, with an AUR account and its SSH key):

```sh
git clone ssh://aur@aur.archlinux.org/twinfm-git.git aur-twinfm-git
cp packaging/aur/twinfm-git/PKGBUILD packaging/aur/twinfm-git/.SRCINFO aur-twinfm-git/
cd aur-twinfm-git && git add PKGBUILD .SRCINFO && git commit -m "TwinFM" && git push
```

After a change to the PKGBUILD, write `.SRCINFO` again with
`makepkg --printsrcinfo > .SRCINFO`. A `-git` package needs no new
version for each commit: `pkgver()` reads it from git when it is built.
