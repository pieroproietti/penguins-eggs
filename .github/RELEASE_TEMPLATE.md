# Penguins' Eggs `{{TAG}}`

[![Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/{{TAG}}/total?style=for-the-badge&logo=github&logoColor=white&label=Downloads&color=2ea44f)](https://github.com/pieroproietti/penguins-eggs/releases/tag/{{TAG}})

Universal static pure-Go suite (`eggs`, `chef`, `wizard` — `{{APP_VERSION}}`) packaged as self-contained `eggs-setup` installers for **`amd64`**, **`arm64`**, **`riscv64`**, and **`loong64`** (`glibc` and `musl` compatible, zero runtime dependencies).

---

{{HIGHLIGHTS_HEADING}}

{{RELEASE_NOTES}}

---

### Quick Installation (`fresh-eggs.sh`)
The easiest way to install or upgrade to the latest release (`amd64`, `arm64`, `riscv64`, and `loong64`):

```bash
ARCH=$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/' -e 's/loongarch64/loong64/')
wget -q --show-progress -O /tmp/eggs-setup "[https://github.com/pieroproietti/penguins-eggs/releases/latest/download/eggs-setup-$](https://github.com/pieroproietti/penguins-eggs/releases/latest/download/eggs-setup-$){ARCH}" && chmod +x /tmp/eggs-setup && sudo /tmp/eggs-setup && rm -f /tmp/eggs-setup
```

*(Pass any `eggs-setup` options such as `-y` to auto-install missing prerequisites or `--usr-bin` to force `/usr/bin`; set `FORCE=1` to reinstall the current version.)*

Alternatively, you can download the static `eggs-setup-<version>-<arch>` binary directly from the Assets below and run it with `sudo`. To remove the suite, run `sudo eggs uninstall` (or `sudo eggs uninstall --purge`).

### Naked ISOs

The `naked` ISOs are minimal, installable, and reproducible CLI systems built with this same `penguins-eggs` release and updated up to the build date.

- **Install:** boot the ISO and run `sudo eggs sysinstall`
- **Customize (optional):** after installation, dress up your system with `sudo chef colibri` (lightweight Xfce4 setup) or run `sudo chef` to choose another recipe

---

{{FULL_CHANGELOG}}
