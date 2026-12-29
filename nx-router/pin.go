package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	pinHashScheme = "pbkdf2-sha256"
	pinHashIter   = 100000
	pinSaltBytes  = 16
	pinKeyBytes   = 32
)

func hashPIN(pin string) (string, error) {
	salt := make([]byte, pinSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, pin, salt, pinHashIter, pinKeyBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", pinHashScheme, pinHashIter, hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

func verifyPINHash(pin, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != pinHashScheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 10000 || iter > 2_000_000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil || len(want) != pinKeyBytes {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pin, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func verifyConfigPIN(c Config, got string) bool {
	if c.PINHash != "" {
		return verifyPINHash(got, c.PINHash)
	}
	if c.PIN != "" {
		g, e := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(c.PIN))
		return subtle.ConstantTimeCompare(g[:], e[:]) == 1
	}
	return true
}
