package config

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"go.yaml.in/yaml/v4"
)

// Credentials points at a file a project already keeps, such as an app's database settings, that
// holds a login's user name and password.
type Credentials struct {
	// File is absolute, under ~, or relative to the logins file's folder.
	File string `yaml:"file"`
	// Format is one of CredentialFormats; empty means the one the file's extension names.
	Format string `yaml:"format"`
	// Section is an ini section, or a dotted path to a table in toml, json or yaml. Empty means
	// the top of the file.
	Section string `yaml:"section"`
	// User and Password are the keys that hold the two values; with the pattern format, regular
	// expressions with one group that captures the value.
	User     string `yaml:"user"`
	Password string `yaml:"password"`
}

// CredentialFormats are the file formats Credentials can read.
var CredentialFormats = []string{"ini", "toml", "json", "yaml", "env", "pattern"}

// check finds mistakes that need no file, so they show up when the logins file is read.
func (c Credentials) check() error {
	if c.File == "" {
		return fmt.Errorf("credentials need a file")
	}
	if c.User == "" || c.Password == "" {
		return fmt.Errorf("credentials need both user and password: the keys that hold them")
	}
	format, err := c.format()
	if err != nil {
		return err
	}
	switch format {
	case "env":
		if c.Section != "" {
			return fmt.Errorf("an env file has no sections")
		}
	case "pattern":
		if c.Section != "" {
			return fmt.Errorf("the pattern format has no sections")
		}
		for _, p := range []string{c.User, c.Password} {
			if _, err := valuePattern(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// format is the file's format: the one given, or else the one its extension names.
func (c Credentials) format() (string, error) {
	if c.Format != "" {
		if !slices.Contains(CredentialFormats, c.Format) {
			return "", fmt.Errorf("credentials format %q is not one of %v", c.Format, CredentialFormats)
		}
		return c.Format, nil
	}
	base := strings.ToLower(filepath.Base(c.File))
	switch ext := filepath.Ext(base); {
	case ext == ".ini" || ext == ".toml" || ext == ".json" || ext == ".yaml":
		return ext[1:], nil
	case ext == ".yml":
		return "yaml", nil
	case base == ".env" || strings.HasPrefix(base, ".env.") || ext == ".env":
		return "env", nil
	}
	return "", fmt.Errorf("cannot tell the format of %s from its name; set format to one of %v", c.File, CredentialFormats)
}

// path resolves the file's path; dir is the logins file's folder.
func (c Credentials) path(dir string) (string, error) {
	p := c.File
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p, nil
}

// load reads the user name and password from the file. Errors name the file, section and keys,
// never a value: parse errors are not passed on, as they can quote the file.
func (c Credentials) load(dir string) (user, password string, err error) {
	if err := c.check(); err != nil {
		return "", "", err
	}
	path, err := c.path(dir)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("reading credentials: %w", err)
	}
	format, _ := c.format()
	if format == "pattern" {
		if user, err = matchValue(data, c.User); err != nil {
			return "", "", fmt.Errorf("%s: user: %w", path, err)
		}
		if password, err = matchValue(data, c.Password); err != nil {
			return "", "", fmt.Errorf("%s: password: %w", path, err)
		}
		return user, password, nil
	}
	values, err := sectionValues(data, format, c.Section)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", path, err)
	}
	where := ""
	if c.Section != "" {
		where = " in " + c.Section
	}
	get := func(key string) (string, error) {
		v, ok := values[key]
		if !ok {
			return "", fmt.Errorf("%s: no key %s%s", path, key, where)
		}
		return v, nil
	}
	if user, err = get(c.User); err != nil {
		return "", "", err
	}
	if password, err = get(c.Password); err != nil {
		return "", "", err
	}
	return user, password, nil
}

// sectionValues reads the text values of one section of a file.
func sectionValues(data []byte, format, section string) (map[string]string, error) {
	switch format {
	case "ini":
		return iniSection(data, section)
	case "env":
		return envValues(data), nil
	}
	var tree map[string]any
	var err error
	switch format {
	case "toml":
		_, err = toml.Decode(string(data), &tree)
	case "json":
		err = json.Unmarshal(data, &tree)
	case "yaml":
		err = yaml.Load(data, &tree)
	}
	if err != nil {
		return nil, fmt.Errorf("not valid %s (details hidden, as they may quote a password)", format)
	}
	if section != "" {
		for _, part := range strings.Split(section, ".") {
			next, ok := tree[part].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("no table %s", section)
			}
			tree = next
		}
	}
	values := map[string]string{}
	for k, v := range tree {
		switch v := v.(type) {
		case string:
			values[k] = v
		case map[string]any, []any, nil:
		default:
			values[k] = fmt.Sprint(v)
		}
	}
	return values, nil
}

// iniSection reads one section of an ini file: key = value lines under [section], or before the
// first section when section is empty. Lines starting with ; or # are comments, and so is the
// rest of an unquoted value from a ; that follows a space.
func iniSection(data []byte, section string) (map[string]string, error) {
	values := map[string]string{}
	current, found := "", section == ""
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == ';' || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSpace(line[1 : len(line)-1])
			found = found || current == section
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || current != section {
			continue
		}
		values[strings.TrimSpace(key)] = unquote(value, " ;")
	}
	if !found {
		return nil, fmt.Errorf("no section [%s]", section)
	}
	return values, nil
}

// envValues reads KEY=value lines, with or without export in front.
func envValues(data []byte) map[string]string {
	values := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		if key, value, ok := strings.Cut(line, "="); ok {
			values[strings.TrimSpace(key)] = unquote(value, " #")
		}
	}
	return values
}

// unquote trims a value and takes off its quotes. An unquoted value ends where comment starts.
func unquote(value, comment string) string {
	v := strings.TrimSpace(value)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
			return v[1 : end+1]
		}
	}
	if i := strings.Index(v, comment); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// valuePattern compiles a pattern that must capture exactly one value.
func valuePattern(p string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, fmt.Errorf("pattern %q: %w", p, err)
	}
	if re.NumSubexp() != 1 {
		return nil, fmt.Errorf("pattern %q must have exactly one group, around the value", p)
	}
	return re, nil
}

// matchValue finds a pattern's first match in the file and returns what its group captured.
func matchValue(data []byte, p string) (string, error) {
	re, err := valuePattern(p)
	if err != nil {
		return "", err
	}
	m := re.FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("pattern %q matches nothing", p)
	}
	return string(m[1]), nil
}
