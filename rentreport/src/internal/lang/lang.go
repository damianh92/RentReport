// Package lang holds every string the add-on shows to a person, in each
// language it speaks.
//
// Messages are named by a key and looked up in a catalog. Code that produces a
// message but does not display it — a pipeline stage explaining why it cannot
// run, say — passes a [Ref] instead of a rendered string, so the translation
// happens where the locale is known.
package lang

import (
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strings"
)

// Default is the language used when the configured one is unknown, and the
// one every other catalog falls back to for a missing key.
const Default = "en"

// Ref is a message that has not been rendered yet: a catalog key and the
// arguments to fill it with. The zero value renders as the empty string.
type Ref struct {
	Key  string
	Args []any
}

// Msg builds a Ref.
func Msg(key string, args ...any) Ref {
	return Ref{Key: key, Args: args}
}

// IsZero reports whether the Ref names no message.
func (r Ref) IsZero() bool { return r.Key == "" }

// Equal reports whether two Refs name the same message with the same
// arguments. Refs hold a slice, so they cannot be compared with ==.
func (r Ref) Equal(other Ref) bool {
	if r.Key != other.Key || len(r.Args) != len(other.Args) {
		return false
	}
	for i := range r.Args {
		if !reflect.DeepEqual(r.Args[i], other.Args[i]) {
			return false
		}
	}
	return true
}

// String returns the key. It exists so a Ref that reaches a log line prints
// something meaningful instead of a struct dump; user facing text must go
// through a Catalog.
func (r Ref) String() string { return r.Key }

// Catalog renders messages in one language.
type Catalog struct {
	locale   string
	messages map[string]string
}

// catalogs holds every language the add-on speaks. English is the reference:
// a key missing from another catalog falls back to it.
var catalogs = map[string]map[string]string{
	"en": english,
	"es": spanish,
}

// built caches one Catalog per language. They are read only after start-up.
var built = func() map[string]*Catalog {
	all := make(map[string]*Catalog, len(catalogs))
	for locale, messages := range catalogs {
		all[locale] = &Catalog{locale: locale, messages: messages}
	}
	return all
}()

// For returns the catalog of a locale, falling back to English.
func For(locale string) *Catalog {
	if catalog, ok := built[normalize(locale)]; ok {
		return catalog
	}
	return built[Default]
}

// Supported reports whether a locale has a catalog of its own.
func Supported(locale string) bool {
	_, ok := built[normalize(locale)]
	return ok
}

// Locales lists the languages the add-on speaks, sorted.
func Locales() []string {
	names := make([]string, 0, len(built))
	for locale := range built {
		names = append(names, locale)
	}
	sort.Strings(names)
	return names
}

// merge folds several catalogs into one. A key defined twice is a mistake the
// tests catch, so the last one simply wins here.
func merge(parts ...map[string]string) map[string]string {
	all := map[string]string{}
	for _, part := range parts {
		for key, text := range part {
			all[key] = text
		}
	}
	return all
}

func normalize(locale string) string {
	locale = strings.ToLower(strings.TrimSpace(locale))
	// Accept "es-AR" and "es_AR" as Spanish; the add-on has no regional
	// variants of its own.
	if cut := strings.IndexAny(locale, "-_"); cut > 0 {
		locale = locale[:cut]
	}
	return locale
}

// Locale returns the language this catalog renders.
func (c *Catalog) Locale() string { return c.locale }

// T renders a message. A key that exists in no catalog is returned wrapped in
// exclamation marks rather than silently blank, so it is obvious on screen.
func (c *Catalog) T(key string, args ...any) string {
	text, ok := c.messages[key]
	if !ok {
		if text, ok = english[key]; !ok {
			return "!" + key + "!"
		}
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// Render resolves a deferred message. A zero Ref renders as the empty string,
// which is what lets callers treat "no reason" and "no message" alike.
func (c *Catalog) Render(r Ref) string {
	if r.IsZero() {
		return ""
	}
	return c.T(r.Key, r.Args...)
}

// HTML renders a message that carries markup of its own, such as a paragraph
// with a link in it. The catalog is written by hand and compiled in, so its
// markup is trusted; the arguments are not, and are escaped.
func (c *Catalog) HTML(key string, args ...any) template.HTML {
	for i, arg := range args {
		if text, ok := arg.(string); ok {
			args[i] = template.HTMLEscapeString(text)
		}
	}
	return template.HTML(c.T(key, args...))
}

// FuncMap exposes the catalog to an html/template.
func (c *Catalog) FuncMap() template.FuncMap {
	return template.FuncMap{
		"t":  c.T,
		"th": c.HTML,
	}
}
