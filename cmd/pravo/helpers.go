package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/spf13/cobra"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/serve"
)

func tftypesFromJSON(attrs json.RawMessage, s *schema.Schema) (tftypes.Value, error) {
	return tftypes.ValueFromJSON(attrs, s.Block.Type())
}

// noArgs is the argument rule of a command that takes none: a stray word is an
// error and not something to ignore. A flag whose value is optional takes it
// only in the form -flag=value, so a value after a space ends up here; the
// message says how to write it. A command that only groups subcommands says that
// the word is not one of them.
func noArgs(cmd *cobra.Command, args []string) error {
	return rejectArgs(cmd, args, cmd.HasSubCommands())
}

// noArgsBesidesSubcommands is noArgs for a command that does its own work and has
// subcommands too, like "plan": a word that is not a subcommand is a stray argument.
func noArgsBesidesSubcommands(cmd *cobra.Command, args []string) error {
	return rejectArgs(cmd, args, false)
}

func rejectArgs(cmd *cobra.Command, args []string, groups bool) error {
	if len(args) == 0 {
		return nil
	}
	path := cmd.CommandPath()
	if groups {
		return fmt.Errorf("unknown command %q for %q; run \"%s -h\" for the commands", args[0], path, path)
	}
	err := fmt.Errorf("%s takes no arguments, but got %q", path, strings.Join(args, " "))
	if hint := refreshValueHint(cmd, args[0]); hint != "" {
		err = fmt.Errorf("%w; %s", err, hint)
	}
	return err
}

// refreshValueHint explains a word that looks like the value of -refresh, which
// is written -refresh=value. It returns "" for any other word.
func refreshValueHint(cmd *cobra.Command, word string) string {
	f := cmd.Flags().Lookup("refresh")
	if f == nil || f.NoOptDefVal == "" || word == "" {
		return ""
	}
	if _, err := parseRefresh(word); err != nil {
		return ""
	}
	return "write the value of -refresh with =, as in -refresh=" + word
}

// hclHint is the hint for a specification that declares no resource and no
// provider and has fields named like blocks of HCL; "" for any other.
// captionHint lists the notes whose first sentence ends in an ellipsis on the card of the graph that pravo serve draws. It is
// a hint and never an error: a long first sentence is still the note, and the hover shows it whole.
func captionHint(root *config.Root) string {
	list := serve.CaptionHints(root)
	if len(list) == 0 {
		return ""
	}
	const show = 10
	var b strings.Builder
	noun := "notes begin"
	if len(list) == 1 {
		noun = "note begins"
	}
	fmt.Fprintf(&b, "hint: %d %s with a sentence that is too long for the caption of a card (%d characters on each of two lines for a resource, %d for a group), "+
		"so the viewer cuts it with an ellipsis. Shorten the first sentence, or move the detail to the second:", len(list), noun, serve.ResourceCaptionLine, serve.GroupCaptionLine)
	for i, h := range list {
		if i == show {
			fmt.Fprintf(&b, "\n  and %d more", len(list)-show)
			break
		}
		kind := ""
		if h.Group {
			kind = " (group)"
		}
		fmt.Fprintf(&b, "\n  %s%s: %q", h.Name, kind, h.Summary)
	}
	return b.String()
}

func hclHint(root *config.Root) string {
	names := root.HCLFieldNames()
	if len(names) == 0 {
		return ""
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "\"" + n + "\""
	}
	subject := "The field " + quoted[0] + " is named like a block"
	if len(names) > 1 {
		subject = "The fields " + strings.Join(quoted, ", ") + " are named like blocks"
	}
	return "hint: this specification declares no resources. " + subject + " of HCL, but pravo has no blocks and does not read them. " +
		"A resource is built through a provider:\n" +
		"  $random: rnd.#Provider\n  pet: $random.#Resource.random_pet & {length: 2}\n" +
		"with rnd imported from \"pravo.dev/providers/hashicorp/random\". See https://pravo.systems/reference/spec-overview.html"
}
