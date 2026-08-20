package lang

import "strings"

// commandKeys names every bot command, in the order the Telegram menu shows
// them. The name and description of each live in the catalogs, which is what
// lets /resend and /reenviar be the same command.
var commandKeys = []string{
	"cmd.status",
	"cmd.last",
	"cmd.period",
	"cmd.cancel",
	"cmd.resend",
	"cmd.link",
	"cmd.help",
}

// Command is one entry of the Telegram command menu.
type Command struct {
	// Action identifies the command regardless of language: "status" for both
	// /status and /estado.
	Action string
	// Name is what the user types in this language, without the slash.
	Name        string
	Description string
}

// CommandKeys lists the catalog keys of the commands.
func CommandKeys() []string {
	keys := make([]string, len(commandKeys))
	copy(keys, commandKeys)
	return keys
}

// Commands renders the command menu in this language.
func (c *Catalog) Commands() []Command {
	menu := make([]Command, 0, len(commandKeys))
	for _, key := range commandKeys {
		menu = append(menu, Command{
			Action:      actionOf(key),
			Name:        c.T(key + ".name"),
			Description: c.T(key + ".desc"),
		})
	}
	return menu
}

// aliases maps every command name of every language onto its action. The bot
// answers all of them whatever the configured locale is, so changing the
// option does not break what the user is used to typing.
var aliases = func() map[string]string {
	all := map[string]string{}
	for _, messages := range catalogs {
		for _, key := range commandKeys {
			if name, ok := messages[key+".name"]; ok {
				all[name] = actionOf(key)
			}
		}
	}
	return all
}()

// Action resolves a typed command name onto the action it triggers. It reports
// false for a name no language uses.
func Action(name string) (string, bool) {
	action, ok := aliases[strings.ToLower(strings.TrimSpace(name))]
	return action, ok
}

// actionOf strips the "cmd." prefix off a command key.
func actionOf(key string) string {
	return strings.TrimPrefix(key, "cmd.")
}
