# winget

`manifests/g/Gadzhik/TwinFM/<version>/` holds the manifests of `Gadzhik.TwinFM`
in the layout of [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs):
a portable package that installs `twinfm-…-windows-amd64.exe` from the GitHub
release as the `twinfm` command. They pass `winget validate`.

## First submission (by hand, once)

The package has to exist in winget-pkgs before CI can update it. From Windows:

```powershell
winget validate --manifest packaging\winget\manifests\g\Gadzhik\TwinFM\0.1.0
# optional local install test (needs admin once: winget settings --enable LocalManifestFiles)
winget install --manifest packaging\winget\manifests\g\Gadzhik\TwinFM\0.1.0
# open the pull request to microsoft/winget-pkgs from your GitHub account
winget install Microsoft.WingetCreate
wingetcreate submit --token <GitHub token with public_repo> packaging\winget\manifests\g\Gadzhik\TwinFM\0.1.0
```

Microsoft's bots check the PR (and scan the exe); a moderator merges it,
usually within a few days. After that `winget install Gadzhik.TwinFM` works.

## Later versions

Once the package is in winget-pkgs, every release can be submitted with

```powershell
wingetcreate update Gadzhik.TwinFM --version 0.2.0 `
  --urls https://github.com/Gadzhik/twinfm/releases/download/v0.2.0/twinfm-v0.2.0-windows-amd64.exe `
  --submit --token <token>
```

In CI this is a step of the release job on `windows-latest` with the token
in a repository secret (e.g. `WINGET_TOKEN`, a classic token with
`public_repo`); it is not added yet because the first submission has to be
merged first.
