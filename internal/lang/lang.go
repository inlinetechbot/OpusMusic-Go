package lang

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var Codes = map[string]string{
	"ar": "العربية",
	"de": "Deutsch",
	"en": "English",
	"es": "Español",
	"fr": "Français",
	"hi": "हिन्दी",
	"ja": "日本語",
	"my": "မြန်မာဘာသာ",
	"pa": "ਪੰਜਾਬੀ",
	"pt": "Português",
	"ru": "Русский",
	"tr": "Türkçe",
	"zh": "中文",
}

type Manager struct {
	languages   map[string]map[string]string
	defaultCode string
}

func New(dir, defaultCode string) (*Manager, error) {
	m := &Manager{
		languages:   make(map[string]map[string]string),
		defaultCode: defaultCode,
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read locales dir %s: %w", dir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		code := strings.TrimSuffix(entry.Name(), ".json")
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var dict map[string]string
		if err := json.Unmarshal(raw, &dict); err != nil {
			return nil, fmt.Errorf("parse locale %s: %w", entry.Name(), err)
		}
		m.languages[code] = dict
	}
	if _, ok := m.languages[m.defaultCode]; !ok {
		m.defaultCode = "en"
	}
	return m, nil
}

func (m *Manager) Get(code string) map[string]string {
	if d, ok := m.languages[code]; ok {
		return d
	}
	if d, ok := m.languages[m.defaultCode]; ok {
		return d
	}
	return m.languages["en"]
}

func (m *Manager) Available() []string {
	codes := make([]string, 0, len(m.languages))
	for c := range m.languages {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	return codes
}

// Fmt formats Python-style "{0}", "{1}" placeholders cleanly.
func Fmt(tpl string, args ...any) string {
	out := tpl
	for i, arg := range args {
		placeholder := fmt.Sprintf("{%d}", i)
		out = strings.ReplaceAll(out, placeholder, fmt.Sprint(arg))
	}
	// Handle format specifiers like {2:.1f} if present
	if strings.Contains(out, "{2:.1f}") && len(args) > 2 {
		out = strings.ReplaceAll(out, "{2:.1f}", fmt.Sprintf("%.1f", args[2]))
	}
	return out
}
