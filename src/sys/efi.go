package sys

import (
	"os"
	"strings"
)

// DetectEmbeddedEFIVendorFile inspects a signed/monolithic GRUB EFI binary for a
// hardcoded "/EFI/<vendor>" prefix (e.g., "debian", "ubuntu", "openkylin", "kylin").
// Returns "" if no specific vendor prefix is found or if it is "BOOT".
func DetectEmbeddedEFIVendorFile(efiPath string) string {
	raw, err := os.ReadFile(efiPath)
	if err != nil {
		return ""
	}
	return DetectEmbeddedEFIVendor(raw)
}

// DetectEmbeddedEFIVendor extracts the vendor directory name from null-terminated "/EFI/<vendor>\x00" strings.
func DetectEmbeddedEFIVendor(raw []byte) string {
	const needle = "/EFI/"
	data := string(raw)
	offset := 0
	for offset < len(data) {
		idx := strings.Index(data[offset:], needle)
		if idx < 0 {
			break
		}
		start := offset + idx + len(needle)
		end := start
		for end < len(data) && (end-start) <= 32 {
			ch := data[end]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
				end++
				continue
			}
			break
		}
		vendor := data[start:end]
		if len(vendor) > 0 && end < len(data) && (data[end] == 0 || strings.HasPrefix(data[end:], "/grub.cfg\x00")) {
			if !strings.EqualFold(vendor, "BOOT") {
				return vendor
			}
		}
		offset = start
	}
	return ""
}
