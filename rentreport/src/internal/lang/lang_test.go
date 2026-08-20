package lang

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestEveryLanguageSaysTheSameThings is the guard that keeps a translation
// from quietly falling back to English: a key added to one catalog and
// forgotten in another fails here rather than in front of the user.
func TestEveryLanguageSaysTheSameThings(t *testing.T) {
	for _, locale := range Locales() {
		if locale == Default {
			continue
		}
		catalog := catalogs[locale]

		var missing, extra []string
		for key := range english {
			if _, ok := catalog[key]; !ok {
				missing = append(missing, key)
			}
		}
		for key := range catalog {
			if _, ok := english[key]; !ok {
				extra = append(extra, key)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)

		if len(missing) > 0 {
			t.Errorf("%s is missing %d keys: %s", locale, len(missing), strings.Join(missing, ", "))
		}
		if len(extra) > 0 {
			t.Errorf("%s has %d keys English does not: %s", locale, len(extra), strings.Join(extra, ", "))
		}
	}
}

// TestATranslationKeepsItsPlaceholders catches the translation that drops a
// %s. Without this the message would render with a %!s(MISSING) in it, which
// is the kind of thing nobody notices until it is on screen.
func TestATranslationKeepsItsPlaceholders(t *testing.T) {
	for _, locale := range Locales() {
		if locale == Default {
			continue
		}
		for key, text := range catalogs[locale] {
			want := verbs(english[key])
			got := verbs(text)
			if strings.Join(want, "") != strings.Join(got, "") {
				t.Errorf("%s %q uses %v, English uses %v", locale, key, got, want)
			}
		}
	}
}

// TestTheTemplatesOnlyAskForKeysThatExist scans the panel for the keys it
// renders. The template is the one place the compiler cannot help.
func TestTheTemplatesOnlyAskForKeysThatExist(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "web", "templates", "*.html"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no templates found to scan: %v", err)
	}

	used := regexp.MustCompile(`\b(?:t|th)\s+"([^"]+)"`)
	seen := 0

	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, match := range used.FindAllStringSubmatch(string(source), -1) {
			seen++
			if _, ok := english[match[1]]; !ok {
				t.Errorf("%s asks for %q, which no catalog defines", filepath.Base(path), match[1])
			}
		}
	}

	if seen == 0 {
		t.Fatal("scanned the templates and found no messages at all, so this test proves nothing")
	}
}

// TestAMissingKeyIsObvious pins the fallback behaviour down: English fills in
// for a language that lacks a key, and a key nobody defines is loud.
func TestAMissingKeyIsObvious(t *testing.T) {
	if got := For("es").T("does.not.exist"); got != "!does.not.exist!" {
		t.Errorf("an undefined key rendered as %q", got)
	}

	// A locale with no catalog of its own gets English rather than nothing.
	if For("fr").T("bot.cancelled.reply") != english["bot.cancelled.reply"] {
		t.Error("an unknown locale did not fall back to English")
	}
}

func TestARegionalLocaleIsStillItsLanguage(t *testing.T) {
	for _, locale := range []string{"es", "ES", "es-AR", "es_419", " es "} {
		if got := For(locale).Locale(); got != "es" {
			t.Errorf("For(%q) returned the %q catalog", locale, got)
		}
	}
	if !Supported("es-AR") {
		t.Error("es-AR is not reported as supported")
	}
	if Supported("fr") {
		t.Error("fr is reported as supported but has no catalog")
	}
}

// TestArgumentsAreEscapedInMarkup guards the one place the catalog is trusted
// with markup: the value may carry HTML, the arguments may not.
func TestArgumentsAreEscapedInMarkup(t *testing.T) {
	got := string(For("en").HTML("panel.google.stored_in", `Rent<script>alert(1)</script>`))

	if strings.Contains(got, "<script>") {
		t.Errorf("an argument was interpolated as markup: %s", got)
	}
	if !strings.Contains(got, "<code>") {
		t.Errorf("the message lost its own markup: %s", got)
	}
}

// TestTheCommandNamesAreUsable checks what Telegram will accept: a command
// name may only hold a-z, 0-9 and underscores, so no accents sneak in.
func TestTheCommandNamesAreUsable(t *testing.T) {
	valid := regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

	for _, locale := range Locales() {
		catalog := For(locale)
		seen := map[string]string{}

		for _, key := range CommandKeys() {
			name := catalog.T(key + ".name")
			if !valid.MatchString(name) {
				t.Errorf("%s %s is %q, which Telegram will not accept", locale, key, name)
			}
			if other, clash := seen[name]; clash {
				t.Errorf("%s uses %q for both %s and %s", locale, name, other, key)
			}
			seen[name] = key
		}
	}
}

// verbs lists the formatting placeholders of a message.
func verbs(text string) []string {
	pattern := regexp.MustCompile(`%[-+# 0-9.\[\]]*[a-zA-Z%]`)

	found := []string{}
	for _, verb := range pattern.FindAllString(text, -1) {
		if verb == "%%" {
			continue
		}
		// Only the verb letter matters; an argument may be reordered in a
		// translation without changing what it renders.
		found = append(found, verb[len(verb)-1:])
	}
	sort.Strings(found)
	return found
}

// TestACommandNameMeansOneThing checks the alias table across languages: if
// two languages used the same word for different commands, one of them would
// silently win.
func TestACommandNameMeansOneThing(t *testing.T) {
	meaning := map[string]string{}

	for _, locale := range Locales() {
		catalog := For(locale)
		for _, key := range CommandKeys() {
			name := catalog.T(key + ".name")
			action := strings.TrimPrefix(key, "cmd.")

			if previous, seen := meaning[name]; seen && previous != action {
				t.Errorf("/%s means %q in one language and %q in another", name, previous, action)
			}
			meaning[name] = action

			if got, ok := Action(name); !ok || got != action {
				t.Errorf("Action(%q) = %q, %v; want %q", name, got, ok, action)
			}
		}
	}

	if _, ok := Action("nonsense"); ok {
		t.Error("an unknown command resolved to an action")
	}
}

// TestNoMessageIsAskedForByAName_ThatDoesNotExist walks the Go sources for the
// keys they render. Together with the template scan this is what covers the
// gap the compiler leaves: a key is a string, and a typo in one would only
// show up the day that branch runs.
func TestNoMessageIsAskedForByANameThatDoesNotExist(t *testing.T) {
	asked := regexp.MustCompile(`(?:lang\.Msg|lang\.Errorf|\.T|\.Errorf|reasonFor\([^,]+,)\(?\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`)

	seen := 0
	for _, path := range goSources(t) {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, match := range asked.FindAllStringSubmatch(string(source), -1) {
			key := match[1]
			// Import paths and MIME types are not messages.
			if strings.Contains(key, "/") {
				continue
			}
			seen++
			if _, ok := english[key]; !ok {
				t.Errorf("%s asks for %q, which no catalog defines", short(path), key)
			}
		}
	}

	if seen == 0 {
		t.Fatal("scanned the sources and found no messages at all, so this test proves nothing")
	}
}

// TestEveryMessageIsUsed keeps the catalogs from collecting messages nothing
// renders any more. A dead message is one more thing to translate for nothing.
func TestEveryMessageIsUsed(t *testing.T) {
	sources := []string{}
	for _, path := range append(goSources(t), templateSources(t)...) {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		sources = append(sources, string(source))
	}

	var unused []string
	for key := range english {
		// The command keys are assembled from a prefix and a suffix, so they
		// never appear whole; TestTheCommandNamesAreUsable covers them.
		if strings.HasPrefix(key, "cmd.") {
			continue
		}
		if !mentions(sources, `"`+key+`"`) {
			unused = append(unused, key)
		}
	}

	sort.Strings(unused)
	if len(unused) > 0 {
		t.Errorf("%d messages are defined but never rendered: %s", len(unused), strings.Join(unused, ", "))
	}
}

func mentions(sources []string, needle string) bool {
	for _, source := range sources {
		if strings.Contains(source, needle) {
			return true
		}
	}
	return false
}

// goSources lists the add-on's own Go files, catalogs and tests excluded.
func goSources(t *testing.T) []string {
	t.Helper()

	var paths []string
	for _, root := range []string{filepath.Join("..", ".."), filepath.Join("..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case entry.IsDir():
				return nil
			case !strings.HasSuffix(path, ".go"):
				return nil
			case strings.HasSuffix(path, "_test.go"):
				return nil
			case strings.Contains(path, filepath.Join("internal", "lang")):
				return nil
			}
			paths = append(paths, path)
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", root, err)
		}
	}

	if len(paths) == 0 {
		t.Fatal("found no Go sources to scan")
	}
	return paths
}

func templateSources(t *testing.T) []string {
	t.Helper()

	paths, err := filepath.Glob(filepath.Join("..", "web", "templates", "*.html"))
	if err != nil {
		t.Fatalf("globbing the templates: %v", err)
	}
	return paths
}

func short(path string) string {
	return filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
}
