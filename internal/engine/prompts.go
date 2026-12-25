package engine

import (
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/dcadolph/ferry/internal/util"
)

// systemTemplate names the template for the system prompt every request shares.
const systemTemplate = "system.tmpl"

// promptFS holds the prompt templates.
//
//go:embed prompts/*.tmpl
var promptFS embed.FS

// prompts holds the parsed prompt templates, each named by its file name.
var prompts = template.Must(template.New("prompts").Funcs(template.FuncMap{
	"inc": util.Inc,
}).ParseFS(promptFS, "prompts/*.tmpl"))

// promptData holds what the prompt templates draw on.
type promptData struct {
	// Summary is the speaker's summary of the situation.
	Summary string
	// Audience describes who will hear the analogy.
	Audience string
	// Skeleton is the structure pulled out of the summary.
	Skeleton Skeleton
	// Preferred lists the worlds the speaker asked the scout for.
	Preferred []string
	// Tried lists the images earlier rounds used and what came of each, one line per image.
	Tried []string
	// Image is the image a draft is written from.
	Image Image
	// Entries lists the drafts being ranked.
	Entries []entry
	// Candidate is the comparison being gated or sharpened.
	Candidate Candidate
	// Hearing is what someone heard in the one-liner being gated.
	Hearing Hearing
	// Verdict is the gate's decision on the comparison being sharpened.
	Verdict Verdict
	// SpokenWarning holds the words that built the spoken version on a warning, when that version
	// alone has to change.
	SpokenWarning string
	// SpokenFails holds why the spoken version alone has to change, when its picture is at fault.
	SpokenFails []SpokenFail
	// Overloaded reports whether the comparison being sharpened has to lose parts of its picture.
	Overloaded bool
	// Problem says what was wrong with the last reply when a request is retried.
	Problem string
}

// entry is one draft as a judge call sees it.
type entry struct {
	// Label is the letter the judge knows the draft by.
	Label string
	// OneLiner is the draft's one-liner.
	OneLiner string
	// Spoken is the draft's spoken version.
	Spoken string
}

// templateFor returns the name of the prompt template for step. The recheck of a sharpened
// comparison uses the gate template, so it is held to the same rules as the drafts.
func templateFor(step Step) string {
	if step == StepRecheck {
		step = StepGate
	}
	return string(step) + ".tmpl"
}

// render executes the named prompt template with data and trims the result.
func render(name string, data promptData) (string, error) {
	var b strings.Builder
	if err := prompts.ExecuteTemplate(&b, name, data); err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrRender, name, err)
	}
	return strings.TrimSpace(b.String()), nil
}
