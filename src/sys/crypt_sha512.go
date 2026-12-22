package sys

import (
	"crypto/rand"
	"crypto/sha512"
	"fmt"
	"strings"
)

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var reservedSystemUsernames = map[string]bool{
	"root":             true,
	"nobody":           true,
	"daemon":           true,
	"bin":              true,
	"sys":              true,
	"sync":             true,
	"games":            true,
	"man":              true,
	"lp":               true,
	"mail":             true,
	"news":             true,
	"uucp":             true,
	"proxy":            true,
	"www-data":         true,
	"backup":           true,
	"list":             true,
	"irc":              true,
	"gnats":            true,
	"sshd":             true,
	"messagebus":       true,
	"systemd-network":  true,
	"systemd-resolve":  true,
	"systemd-timesync": true,
	"polkitd":          true,
	"rtkit":            true,
	"colord":           true,
	"avahi":            true,
	"gdm":              true,
	"sddm":             true,
	"lightdm":          true,
}

// ValidatePosixUsername validates username against strict POSIX portable syntax
// (^[a-z_][a-z0-9_-]{0,31}$) and rejects reserved system accounts.
func ValidatePosixUsername(username string) error {
	if len(username) == 0 || len(username) > 32 {
		return fmt.Errorf("invalid username %q: must match ^[a-z_][a-z0-9_-]{0,31}$", username)
	}
	first := username[0]
	if !((first >= 'a' && first <= 'z') || first == '_') {
		return fmt.Errorf("invalid username %q: must start with lowercase letter or '_'", username)
	}
	for i := 1; i < len(username); i++ {
		c := username[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return fmt.Errorf("invalid username %q: must match ^[a-z_][a-z0-9_-]{0,31}$", username)
		}
	}
	if reservedSystemUsernames[username] {
		return fmt.Errorf("invalid username %q: reserved system account", username)
	}
	return nil
}

func isCryptBase64Run(s string, minLen, maxLen int) bool {
	if len(s) < minLen || (maxLen > 0 && len(s) > maxLen) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '/') {
			return false
		}
	}
	return true
}

// IsShadowPasswordHash reports whether s is a well-formed crypt(3) password hash
// ($1$ MD5, $2a$/$2b$/$2x$/$2y$ bcrypt, $5$ SHA-256, $6$ SHA-512, $y$/$gy$ yescrypt)
// safe for /etc/shadow, avoiding false positives on plaintext passwords starting with "$".
func IsShadowPasswordHash(s string) bool {
	if len(s) < 20 || s[0] != '$' || strings.ContainsAny(s, ":\r\n\x00 \t") {
		return false
	}
	parts := strings.Split(s[1:], "$")
	if len(parts) < 3 {
		return false
	}
	id := parts[0]
	switch id {
	case "1":
		// $1$<salt>$<22-char hash>
		return len(parts) == 3 && len(parts[1]) >= 1 && len(parts[1]) <= 16 && isCryptBase64Run(parts[2], 22, 22)

	case "2a", "2b", "2x", "2y":
		// $2b$<2-digit cost>$<22-char salt + 31-char hash = 53 chars>
		if len(parts) != 3 || len(parts[1]) != 2 {
			return false
		}
		if parts[1][0] < '0' || parts[1][0] > '9' || parts[1][1] < '0' || parts[1][1] > '9' {
			return false
		}
		return isCryptBase64Run(parts[2], 53, 53)

	case "5", "6":
		wantLen := 43
		if id == "6" {
			wantLen = 86
		}
		rest := parts[1:]
		if len(rest) == 3 {
			if !strings.HasPrefix(rest[0], "rounds=") || len(rest[0]) <= len("rounds=") {
				return false
			}
			for i := len("rounds="); i < len(rest[0]); i++ {
				if rest[0][i] < '0' || rest[0][i] > '9' {
					return false
				}
			}
			rest = rest[1:]
		}
		if len(rest) != 2 || len(rest[0]) < 1 || len(rest[0]) > 16 {
			return false
		}
		return isCryptBase64Run(rest[1], wantLen, wantLen)

	case "y", "gy":
		// $y$<params>$<salt>$<43-char hash>
		if len(parts) != 4 || len(parts[1]) == 0 || len(parts[2]) == 0 {
			return false
		}
		return isCryptBase64Run(parts[3], 43, 86)
	}
	return false
}

// HashShadowPassword generates an /etc/shadow-compatible hash ($6$ SHA-512 crypt)
// using only the Go standard library (zero CGO, zero external dependencies).
// If password is already a recognized crypt(3) hash ($6$, $5$, $y$, $2b$, $1$, ...),
// it is returned unchanged.
func HashShadowPassword(password string) (string, error) {
	if strings.ContainsAny(password, "\r\n\x00") {
		return "", fmt.Errorf("password contains invalid control characters")
	}
	if IsShadowPasswordHash(password) {
		return password, nil
	}
	salt, err := randomCryptSalt(16)
	if err != nil {
		return "", err
	}
	return CryptSHA512(password, salt), nil
}

func randomCryptSalt(length int) (string, error) {
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random salt: %w", err)
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = cryptAlphabet[int(b)%len(cryptAlphabet)]
	}
	return string(out), nil
}

// CryptSHA512 implements the glibc "$6$" specification (Ulrich Drepper, 5000 rounds).
func CryptSHA512(password, salt string) string {
	salt = strings.TrimPrefix(salt, "$6$")
	if idx := strings.IndexByte(salt, '$'); idx >= 0 {
		salt = salt[:idx]
	}
	if len(salt) > 16 {
		salt = salt[:16]
	}

	keyBytes := []byte(password)
	saltBytes := []byte(salt)
	keyLen := len(keyBytes)
	saltLen := len(saltBytes)

	// Digest B = SHA512(key + salt + key)
	hB := sha512.New()
	hB.Write(keyBytes)
	hB.Write(saltBytes)
	hB.Write(keyBytes)
	sumB := hB.Sum(nil)

	// Digest A
	hA := sha512.New()
	hA.Write(keyBytes)
	hA.Write(saltBytes)
	for cnt := keyLen; cnt > 64; cnt -= 64 {
		hA.Write(sumB)
	}
	if rem := keyLen % 64; rem > 0 {
		hA.Write(sumB[:rem])
	} else if keyLen > 0 {
		hA.Write(sumB)
	}
	for cnt := keyLen; cnt > 0; cnt >>= 1 {
		if cnt&1 != 0 {
			hA.Write(sumB)
		} else {
			hA.Write(keyBytes)
		}
	}
	sumA := hA.Sum(nil)

	// Sequence P of length keyLen derived from DP = SHA512(key * keyLen)
	hDP := sha512.New()
	for i := 0; i < keyLen; i++ {
		hDP.Write(keyBytes)
	}
	sumDP := hDP.Sum(nil)
	seqP := make([]byte, 0, keyLen)
	for cnt := keyLen; cnt >= 64; cnt -= 64 {
		seqP = append(seqP, sumDP...)
	}
	if rem := keyLen % 64; rem > 0 {
		seqP = append(seqP, sumDP[:rem]...)
	}

	// Sequence S of length saltLen derived from DS = SHA512(salt * (16 + sumA[0]))
	hDS := sha512.New()
	roundsDS := 16 + int(sumA[0])
	for i := 0; i < roundsDS; i++ {
		hDS.Write(saltBytes)
	}
	sumDS := hDS.Sum(nil)
	seqS := make([]byte, 0, saltLen)
	for cnt := saltLen; cnt >= 64; cnt -= 64 {
		seqS = append(seqS, sumDS...)
	}
	if rem := saltLen % 64; rem > 0 {
		seqS = append(seqS, sumDS[:rem]...)
	}

	// 5000 stretching rounds
	cur := sumA
	for i := 0; i < 5000; i++ {
		hC := sha512.New()
		if i&1 != 0 {
			hC.Write(seqP)
		} else {
			hC.Write(cur)
		}
		if i%3 != 0 {
			hC.Write(seqS)
		}
		if i%7 != 0 {
			hC.Write(seqP)
		}
		if i&1 != 0 {
			hC.Write(cur)
		} else {
			hC.Write(seqP)
		}
		cur = hC.Sum(nil)
	}

	var out strings.Builder
	out.Grow(4 + saltLen + 86)
	out.WriteString("$6$")
	out.WriteString(salt)
	out.WriteByte('$')

	pairs := [][3]int{
		{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45},
		{25, 46, 4}, {47, 5, 26}, {6, 27, 48}, {28, 49, 7},
		{50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32},
		{12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57},
		{37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19},
		{62, 20, 41},
	}
	for _, p := range pairs {
		b64From24Bit(&out, cur[p[0]], cur[p[1]], cur[p[2]], 4)
	}
	b64From24Bit(&out, 0, 0, cur[63], 2)

	return out.String()
}

func b64From24Bit(out *strings.Builder, b2, b1, b0 byte, n int) {
	w := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
	for i := 0; i < n; i++ {
		out.WriteByte(cryptAlphabet[w&0x3f])
		w >>= 6
	}
}
