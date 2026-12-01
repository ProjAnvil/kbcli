package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// EnvPrefix is the prefix for environment overrides of settings.
const EnvPrefix = "KBCLI_"

// EnvNameForField maps a settings key to its environment variable. For
// example, api_key maps to KBCLI_API_KEY and top_k maps to KBCLI_TOP_K.
func EnvNameForField(key string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
}

// applyEnvOverrides applies KBCLI_* variables on top of loaded settings.
// Environment values win over the config file. Blank values are skipped so a
// template with empty entries cannot clear a configured secret.
func (c *Config) applyEnvOverrides() error {
	for _, key := range FieldKeys() {
		name := EnvNameForField(key)
		raw, ok := os.LookupEnv(name)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		value := strings.TrimSpace(raw)
		field, _ := FieldByKey(key)
		if key == "profile" {
			value = canonicalProfile(value)
		}
		switch field.Kind {
		case FieldString:
			if err := c.setString(key, value); err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
		case FieldEnum:
			valid := false
			for _, opt := range field.Options {
				if value == opt {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("config: env %s must be one of %s, got %q",
					name, strings.Join(field.Options, ", "), value)
			}
			if err := c.setString(key, value); err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
		case FieldBool:
			parsed, err := parseBool(value)
			if err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
			if err := c.setBool(key, parsed); err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
		case FieldInt:
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
			if float64(parsed) < field.Min || float64(parsed) > field.Max {
				return fmt.Errorf("config: env %s must be %g..%g, got %d",
					name, field.Min, field.Max, parsed)
			}
			if err := c.setInt(key, parsed); err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
		case FieldFloat:
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
			if parsed < field.Min || parsed > field.Max {
				return fmt.Errorf("config: env %s must be %g..%g, got %g",
					name, field.Min, field.Max, parsed)
			}
			if err := c.setFloat(key, parsed); err != nil {
				return fmt.Errorf("config: env %s: %w", name, err)
			}
		}
	}
	if raw, ok := os.LookupEnv("KBCLI_SETUP_DONE"); ok && strings.TrimSpace(raw) != "" {
		parsed, err := parseBool(raw)
		if err != nil {
			return fmt.Errorf("config: env KBCLI_SETUP_DONE: %w", err)
		}
		c.SetupDone = parsed
	}
	return nil
}
