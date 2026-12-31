package config

import "testing"

func TestCheckNewPassword(t *testing.T) {
	for password, ok := range map[string]bool{"": false, "1234567": false, "12345678": true, "ääääääää": true, "äää äää": false} {
		if err := CheckNewPassword(password); (err == nil) != ok {
			t.Errorf("%q: %v", password, err)
		}
	}
}

// A short password from before the rule goes on working.
func TestAnOldShortPasswordStaysValid(t *testing.T) {
	settingsFile(t, `{"master_password": "old"}`)
	cfg, err := Load()
	if err != nil || !VerifyPassword("old", cfg.MasterPassword) {
		t.Errorf("Load = %v, and the password no longer works", err)
	}
}
