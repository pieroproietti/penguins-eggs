package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"penguins-eggs/src/system"
)

func printLuksProfileSummary(cfg system.LuksCryptoConfig) {
	n := cfg.Normalized()
	fmt.Println("================================================================")
	fmt.Println("  ENCRYPTION PROFILE SUMMARY (LUKS2 / BELL)")
	fmt.Println("================================================================")
	fmt.Printf("  • Cipher:          %s (%d-bit)\n", n.Cipher, n.KeySize)
	fmt.Printf("  • Hash / Sector:   %s / %d B\n", n.Hash, n.SectorSize)
	fmt.Printf("  • Key Derivation:  %s\n", n.Pbkdf)
	if n.Pbkdf == "pbkdf2" {
		fmt.Printf("  • Iter Time:       %d ms\n", n.IterTime)
	} else {
		fmt.Printf("  • Memory / CPU:    %d KiB / %d thread(s)\n", n.PbkdfMemory, n.PbkdfParallel)
	}
	fmt.Println("================================================================")
}

// promptLuksSettings acquisisce la configurazione algoritmica LUKS2 e la passphrase
// (da EGGS_LUKS_PASSPHRASE in modalità non interattiva, oppure tramite TUI).
func promptLuksSettings(nonInteractive bool) (string, system.LuksCryptoConfig, error) {
	defCfg := system.DefaultLuksCryptoConfig()

	if envPass := os.Getenv("EGGS_LUKS_PASSPHRASE"); envPass != "" {
		fmt.Println("==> LUKS2: passphrase rilevata da EGGS_LUKS_PASSPHRASE (profilo Maximum Security).")
		printLuksProfileSummary(defCfg)
		return envPass, defCfg, nil
	}

	if nonInteractive {
		fmt.Printf("==> LUKS2 (-y): utilizzo configurazione default e passphrase default %q.\n", system.DefaultLuksPassphrase)
		printLuksProfileSummary(defCfg)
		return system.DefaultLuksPassphrase, defCfg, nil
	}

	cfg, err := promptLuksCryptoConfig()
	if err != nil {
		return "", defCfg, err
	}

	pass, err := promptLuksPassphrase()
	if err != nil {
		return "", cfg, err
	}
	return pass, cfg, nil
}

func promptLuksCryptoConfig() (system.LuksCryptoConfig, error) {
	cfg := system.DefaultLuksCryptoConfig()

	useDefault, err := tuiConfirm("Use the default LUKS2 configuration (Recommended: Maximum Security)?", true)
	if err != nil {
		return cfg, err
	}
	if useDefault {
		printLuksProfileSummary(cfg)
		return cfg, nil
	}

	for {
		if val, err := tuiSelect("Encryption cipher:", []tuiOption{
			{Label: "aes-xts-plain64     (default, hardware-accelerated AES-NI)", Value: "aes-xts-plain64"},
			{Label: "serpent-xts-plain64 (high security margin, slower)", Value: "serpent-xts-plain64"},
			{Label: "twofish-xts-plain64", Value: "twofish-xts-plain64"},
		}, 0); err == nil {
			cfg.Cipher = val
		} else {
			return cfg, err
		}

		if val, err := tuiSelect("Key size:", []tuiOption{
			{Label: "512 bit (AES-256-XTS standard)", Value: "512"},
			{Label: "256 bit (AES-128-XTS)", Value: "256"},
		}, 0); err == nil {
			cfg.KeySize, _ = strconv.Atoi(val)
		} else {
			return cfg, err
		}

		if val, err := tuiSelect("Hash algorithm:", []tuiOption{
			{Label: "sha256 (default)", Value: "sha256"},
			{Label: "sha512", Value: "sha512"},
		}, 0); err == nil {
			cfg.Hash = val
		} else {
			return cfg, err
		}

		if val, err := tuiSelect("Key derivation function (PBKDF):", []tuiOption{
			{Label: "argon2id (recommended, default LUKS2)", Value: "argon2id"},
			{Label: "argon2i", Value: "argon2i"},
			{Label: "pbkdf2", Value: "pbkdf2"},
		}, 0); err == nil {
			cfg.Pbkdf = val
		} else {
			return cfg, err
		}

		if cfg.Pbkdf == "pbkdf2" {
			if val, err := tuiSelect("PBKDF2 iteration time:", []tuiOption{
				{Label: "2 seconds (default)", Value: "2000"},
				{Label: "5 seconds", Value: "5000"},
				{Label: "10 seconds", Value: "10000"},
			}, 0); err == nil {
				cfg.IterTime, _ = strconv.Atoi(val)
			} else {
				return cfg, err
			}
		} else {
			if val, err := tuiSelect("Argon2 memory cost:", []tuiOption{
				{Label: "512 MiB (default)", Value: "524288"},
				{Label: "1 GiB", Value: "1048576"},
				{Label: "2 GiB", Value: "2097152"},
			}, 0); err == nil {
				cfg.PbkdfMemory, _ = strconv.Atoi(val)
			} else {
				return cfg, err
			}
			if val, err := tuiSelect("Argon2 parallel threads:", []tuiOption{
				{Label: "4 threads (default)", Value: "4"},
				{Label: "1 thread", Value: "1"},
				{Label: "2 threads", Value: "2"},
				{Label: "8 threads", Value: "8"},
			}, 0); err == nil {
				cfg.PbkdfParallel, _ = strconv.Atoi(val)
			} else {
				return cfg, err
			}
		}

		printLuksProfileSummary(cfg)
		ok, err := tuiConfirm("Confirm this encryption profile?", true)
		if err != nil {
			return cfg, err
		}
		if ok {
			return cfg, nil
		}
	}
}

func promptLuksPassphrase() (string, error) {
	useDefault, err := tuiConfirm(
		fmt.Sprintf("Use default passphrase %q for LUKS encryption?", system.DefaultLuksPassphrase),
		true,
	)
	if err != nil {
		return "", err
	}
	if useDefault {
		return system.DefaultLuksPassphrase, nil
	}

	for {
		p1, err := tuiPassword("Enter LUKS passphrase")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(p1) == "" {
			fmt.Println("La passphrase non può essere vuota.")
			continue
		}
		p2, err := tuiPassword("Confirm LUKS passphrase")
		if err != nil {
			return "", err
		}
		if p1 != p2 {
			fmt.Println("Le passphrase non coincidono. Riprova.")
			continue
		}
		return p1, nil
	}
}
