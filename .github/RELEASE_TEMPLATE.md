# Penguins' Eggs `{{TAG}}`

[![Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/{{TAG}}/total?style=for-the-badge&logo=github&logoColor=white&label=Downloads&color=2ea44f)](https://github.com/pieroproietti/penguins-eggs/releases/tag/{{TAG}})

Universal static pure-Go suite (`eggs`, `chef`, `wizard` — `{{APP_VERSION}}`) packaged as self-contained `eggs-setup` installers for **`amd64`**, **`arm64`**, **`riscv64`**, and **`loong64`** (`glibc` and `musl` compatible, zero runtime dependencies).

---

{{HIGHLIGHTS_HEADING}}

{{RELEASE_NOTES}}

---

### Quick Install / Uninstall
Download `eggs-setup-<version>-<arch>` for your architecture (`amd64`, `arm64`, `riscv64`, or `loong64`) from the [latest release](https://github.com/pieroproietti/penguins-eggs/releases/latest) (or the Assets below), then run:

```bash
chmod +x eggs-setup-*
sudo ./eggs-setup-*
```

*(Optional: `-y` to auto-install prerequisites, `--usr-bin` to force `/usr/bin`, or `FORCE=1` to reinstall.)*

To remove the suite:
- `sudo eggs uninstall`: removes binaries (`eggs`, `chef`, `wizard`), keeping config files.
- `sudo eggs uninstall --purge`: removes binaries, config files, and data completely.

### Naked ISOs

The `naked` ISOs are minimal, installable, and reproducible CLI systems built with this same `penguins-eggs` release and updated up to the build date.

- **Install:** boot the ISO and run `sudo eggs sysinstall`
- **Customize (optional):** after installation, dress up your system with `sudo chef colibri` (lightweight Xfce4 setup) or run `sudo chef` to choose another recipe

---

{{FULL_CHANGELOG}}
