package system

import (
	"crypto/rand"
	"crypto/sha512"
	"fmt"
	"strings"
)

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// HashShadowPassword genera un hash compatibile /etc/shadow ($6$ SHA-512 crypt)
// usando esclusivamente la standard library di Go (zero CGO, zero dipendenze esterne).
// Se password inizia già con "$", viene restituita invariata come hash precalcolato.
func HashShadowPassword(password string) (string, error) {
	if strings.HasPrefix(password, "$") {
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
		return "", fmt.Errorf("generazione salt casuale: %w", err)
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = cryptAlphabet[int(b)%len(cryptAlphabet)]
	}
	return string(out), nil
}

// CryptSHA512 implementa la specifica glibc "$6$" (Ulrich Drepper, 5000 round).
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

	// Sequenza P di lunghezza keyLen derivata da DP = SHA512(key * keyLen)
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

	// Sequenza S di lunghezza saltLen derivata da DS = SHA512(salt * (16 + sumA[0]))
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

	// 5000 round di stretching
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
