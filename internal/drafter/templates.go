package drafter

import (
	"fmt"
	"strings"
)

// LengthCompact and LengthStandard control generated cold email verbosity.
const (
	LengthCompact    = "compact"
	LengthStandard   = "standard"
	TemplatesPerMode = 16
)

// NormalizeLength coerces unknown length values to LengthStandard.
func NormalizeLength(length string) string {
	if strings.EqualFold(strings.TrimSpace(length), LengthCompact) {
		return LengthCompact
	}
	return LengthStandard
}

type draftContext struct {
	FirstName     string
	Startup       string
	Sector        string
	Role          string
	CandName      string
	Edu           string
	Company       string
	ProjName      string
	ProjSummary   string
	CandStack     string
	SubjectStack  string
	MatchedSingle string
	CandLeadSkill string
	Hooks         []string
}

func (c draftContext) hookFor(variant int) string {
	if len(c.Hooks) == 0 {
		return "shipping core engineering infrastructure"
	}
	return c.Hooks[variant%len(c.Hooks)]
}

func (c draftContext) credLine() string {
	if c.Company != "" && c.Edu != "" {
		return fmt.Sprintf("After working at %s while finishing my degree at %s", c.Company, c.Edu)
	}
	if c.Company != "" {
		return fmt.Sprintf("Having worked on backend delivery at %s", c.Company)
	}
	if c.Edu != "" {
		return fmt.Sprintf("Currently wrapping up %s", c.Edu)
	}
	return "Across my recent engineering builds"
}

func (c draftContext) credInlinePhrase() string {
	if c.Company != "" {
		return fmt.Sprintf("my experience at %s", c.Company)
	}
	if c.Edu != "" {
		return fmt.Sprintf("my coursework at %s", c.Edu)
	}
	return fmt.Sprintf("daily engineering work in %s", c.stackToken())
}

func (c draftContext) credSuffix() string {
	if c.Company != "" {
		return fmt.Sprintf("Previously at %s.", c.Company)
	}
	if c.Edu != "" {
		low := strings.ToLower(c.Edu)
		if strings.Contains(low, "b.tech") || strings.Contains(low, "b.e.") || strings.Contains(low, "m.tech") ||
			strings.Contains(low, "b.sc") || strings.Contains(low, "m.sc") || strings.Contains(low, "degree") ||
			strings.Contains(low, "computer science") || strings.Contains(low, "engineering") {
			return fmt.Sprintf("Currently completing %s.", c.Edu)
		}
		return fmt.Sprintf("Currently at %s.", c.Edu)
	}
	return ""
}

func (c draftContext) projTitle(fallback string) string {
	if c.ProjName != "" {
		return c.ProjName
	}
	if fallback != "" {
		return fallback
	}
	return "Engineering"
}

func (c draftContext) projSentence(compact bool) string {
	name := c.ProjName
	sum := c.ProjSummary
	stack := c.CandStack
	switch {
	case name != "" && sum != "" && stack != "":
		if compact {
			if strings.ContainsRune(sum, '(') || strings.ContainsRune(sum, ')') {
				return fmt.Sprintf("I recently built %s — %s with %s.", name, lowercaseFirst(sum), stack)
			}
			return fmt.Sprintf("I recently built %s (%s) with %s.", name, lowercaseFirst(sum), stack)
		}
		if strings.ContainsRune(sum, '(') || strings.ContainsRune(sum, ')') {
			return fmt.Sprintf("I recently built %s — %s, working directly with %s.", name, lowercaseFirst(sum), stack)
		}
		return fmt.Sprintf("I recently built %s (%s), working directly with %s.", name, lowercaseFirst(sum), stack)
	case name != "" && sum != "":
		return fmt.Sprintf("I recently built %s — %s.", name, lowercaseFirst(sum))
	case name != "" && stack != "":
		return fmt.Sprintf("I recently built %s using %s.", name, stack)
	case name != "":
		return fmt.Sprintf("I recently shipped %s.", name)
	case stack != "":
		return fmt.Sprintf("I have been building production tooling in %s.", stack)
	default:
		return "I have been shipping reliable backend systems and developer tools."
	}
}

func (c draftContext) subjTag() string {
	if c.SubjectStack != "" {
		return c.SubjectStack
	}
	if c.Sector != "" {
		return c.Sector
	}
	return "Engineering"
}

func (c draftContext) stackToken() string {
	if c.MatchedSingle != "" {
		return c.MatchedSingle
	}
	if c.CandLeadSkill != "" {
		return c.CandLeadSkill
	}
	if c.Sector != "" {
		return c.Sector
	}
	return "backend engineering"
}

func (c draftContext) overlapClaimClause() string {
	if c.MatchedSingle != "" {
		return fmt.Sprintf("That stack overlap in %s feels very close to what your team runs in production.", c.MatchedSingle)
	}
	if c.CandLeadSkill != "" {
		return fmt.Sprintf("My recent execution in %s should translate quickly to your engineering roadmap.", c.CandLeadSkill)
	}
	return "My recent hands-on engineering builds should let me ramp up quickly on your roadmap."
}

type templateEntry struct {
	build func(c draftContext, hook string) (subject, body string)
}

func renderTemplate(tone, length string, variant int, c draftContext) (subject, body string, index int) {
	if variant < 0 {
		variant = 0
	}
	idx := variant % TemplatesPerMode
	// Alternate founder hook on odd clicks when the founder has >=2 concrete hooks.
	hook := c.hookFor(variant / 2)

	var bank []templateEntry
	switch NormalizeTone(tone) {
	case ToneWarmPeer:
		if NormalizeLength(length) == LengthCompact {
			bank = warmPeerCompactTemplates
		} else {
			bank = warmPeerStandardTemplates
		}
	case ToneShort3Liner:
		if NormalizeLength(length) == LengthCompact {
			bank = short3LinerCompactTemplates
		} else {
			bank = short3LinerStandardTemplates
		}
	default:
		if NormalizeLength(length) == LengthCompact {
			bank = directTechnicalCompactTemplates
		} else {
			bank = directTechnicalStandardTemplates
		}
	}

	subj, text := bank[idx].build(c, lowercaseFirst(trimPeriod(hook)))
	lines := strings.Split(text, "\n")
	for i := range lines {
		for strings.Contains(lines[i], "  ") {
			lines[i] = strings.ReplaceAll(lines[i], "  ", " ")
		}
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(subj), strings.TrimSpace(strings.Join(lines, "\n")), idx + 1
}

// -----------------------------------------------------------------------------
// TONE 1A: Direct Technical — Standard (16 distinct angles, ~80-110 words)
// -----------------------------------------------------------------------------
var directTechnicalStandardTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s (%s)", c.projTitle("Systems"), c.Startup, c.subjTag()),
			fmt.Sprintf("Hi %s,\n\nReading up on %s, seeing how you %s caught my eye right away.\n\n%s %s %s\n\nOpen to a 10-minute technical chat or sharing the repo if you need a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.overlapClaimClause(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s (%s)", c.Startup, c.Role, c.projTitle(c.subjTag())),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s—rare to see an engineering team ship that cleanly in %s.\n\n%s My work on %s maps directly to the core problems on your roadmap.\n\nWould love to send over two short benchmarks and grab 15 mins if you're hiring a %s.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.credLine()+", "+lowercaseFirst(c.projSentence(false)), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s / %s — %s", c.Startup, c.subjTag(), c.projTitle("Portfolio")),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s.\n\n%s Debugging real latency and reliability edge cases there gave me hands-on depth in %s. %s\n\nCould I share the GitHub repo and hop on a quick 10-min engineering intro for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s architecture + %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nRespect the engineering tradeoff behind how %s %s.\n\n%s Rather than pitching a generic CV, I built something right next to %s's problem space and would love to contribute directly.\n\nHave 10 mins this week to see if a %s could take load off the team?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.Startup, c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Hands-on %s work for %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nCame across how %s %s while digging through recent %s tools.\n\n%s %s Writing production code in %s is where I spend most of my week.\n\nIf you're expanding the core team, happy to share code samples for a %s role.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s's %s stack (%s)", c.Startup, c.subjTag(), c.CandName),
			fmt.Sprintf("Hi %s,\n\nHow %s %s stood out because most %s teams overlook that layer early.\n\n%s I kept scope tight and verified throughput end-to-end. %s\n\nOpen to a brief 10-minute chat to walk through what I've shipped for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s intern candidate — %s", c.Role, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s—solid execution across %s.\n\n%s Between that build and %s, I can ramp up fast on %s's codebase without heavy hand-holding.\n\nCan I drop a link to the repo or book 10 mins with you or an eng lead?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.subjTag(), c.projSentence(false), c.credInlinePhrase(), c.Startup, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s (%s)", c.projTitle(c.stackToken()), c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nLooking at %s's roadmap—specifically how you %s—stood out right away.\n\n%s %s\n\nWould you have 10 mins next week to chat about pitching in on %s tasks as a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s systems builder", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nDug into %s this week and really admired how you %s.\n\n%s Solving cold-path and correctness issues in %s prepared me well for fast-moving product teams.\n\nMind if I send the repo or grab 12 mins to discuss a %s stint?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick engineering note — %s x %s", c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nSaw the engineering focus behind how %s %s.\n\n%s %s Working daily with %s makes me confident I could contribute PRs inside week one.\n\nOpen to taking a quick look at my %s writeup or chatting for 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.projTitle("technical"), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Shipping in %s — %s (%s)", c.stackToken(), c.projTitle("Eng"), c.Startup),
			fmt.Sprintf("Hi %s,\n\nYour approach at %s—especially how you %s—resonated immediately.\n\n%s %s I enjoy owning messy infrastructure details end-to-end.\n\nCould we do a quick 10-minute call if you're bringing on a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s %s inquiry — %s", c.Startup, c.Role, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nWhile exploring %s engineering teams, seeing how %s %s stood out.\n\n%s I focused heavily on clean tests and predictable runtime behavior in %s.\n\nHappy to share code or jump on a 10-min call whenever you have a window.\n\nBest,\n%s",
				c.FirstName, c.Sector, c.Startup, h, c.projSentence(false), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // %s build note", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nI noticed %s %s, which touches challenges I've spent months exploring.\n\n%s %s That work aligns tightly with your stack in %s.\n\nWould love to share the repo or steal 10 mins for a %s conversation.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.subjTag(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Can I ship %s PRs for %s?", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nThe way %s %s sets a high technical bar.\n\n%s %s I am looking to join a high-velocity %s team where I can write production %s code immediately.\n\nOpen to a 10-min technical intro this week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Sector, c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s — %s", c.projTitle(c.stackToken()), c.Role, c.Startup),
			fmt.Sprintf("Hi %s,\n\nSeeing how %s %s got me reading through your architecture.\n\n%s Getting deep into %s taught me to keep failure modes explicit and codebases lean.\n\nWould you be open to a quick repo review or 10-min chat for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s engineering (%s)", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nHow %s %s caught my attention—it solves a problem I've run into firsthand.\n\n%s %s Working extensively in %s means I can pick up tickets quickly as a %s.\n\nHappy to share links or talk for 10 mins this week.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
}

// -----------------------------------------------------------------------------
// TONE 1B: Direct Technical — Compact (16 distinct angles, ~45-65 words)
// -----------------------------------------------------------------------------
var directTechnicalCompactTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s (%s)", c.projTitle(c.stackToken()), c.Startup, c.subjTag()),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s.\n\n%s Open to a 10-min chat about how my %s work fits a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nSeeing how %s %s stood out.\n\n%s Happy to send the repo or hop on a quick 10-min call for a %s opening.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s %s — %s", c.Startup, c.stackToken(), c.CandName),
			fmt.Sprintf("Hi %s,\n\nLiked the technical bet behind how %s %s.\n\n%s Can I share code samples for a %s stint?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick %s note for %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s.\n\n%s If %s velocity helps, open to 10 mins for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s (%s)", c.projTitle(c.stackToken()), c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nDug into how %s %s this week.\n\n%s Would love to pitch in as a %s—open to 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s engineering — %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nHow %s %s directly mirrors tools I've been building.\n\n%s Mind if I send my repo for a %s spot?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s / %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nImpressed that %s %s.\n\n%s Looking to contribute in %s as a %s—10 mins this week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s %s stack", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s.\n\n%s %s Open to sharing the repo or chatting briefly?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.credSuffix(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s — %s", c.Startup, c.CandName, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nRead about how %s %s.\n\n%s Happy to show how that %s work translates on a 10-min call.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s PRs? (%s)", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nChecking out %s, seeing you %s caught my eye.\n\n%s Open to a %s who ships clean %s code?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s -> %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nSmart execution at %s—especially how you %s.\n\n%s Could I share the link or grab 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s (%s) — quick intro", c.Startup, c.Role),
			fmt.Sprintf("Hi %s,\n\nSaw that %s %s.\n\n%s Looking for a %s role in %s—worth a 10-min intro?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.Sector, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Working on %s — %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nReally sharp how %s %s.\n\n%s Can I send over my build notes for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s.\n\n%s Want a quick repo walkthrough for %s work?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nSeeing how %s %s lined up well with what I build.\n\n%s Open to a 10-min engineering chat?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // %s", c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nLiked how %s %s.\n\n%s Mind if I share the repo for a %s opening?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
}

// -----------------------------------------------------------------------------
// TONE 2A: Warm Peer — Standard (16 distinct angles, ~80-110 words)
// -----------------------------------------------------------------------------
var warmPeerStandardTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick note on %s + %s", c.Startup, c.projTitle(c.subjTag())),
			fmt.Sprintf("Hi %s,\n\nReally enjoyed digging into how %s %s—it tackles a real bottleneck cleanly.\n\n%s %s Spending my time building in %s makes %s's roadmap genuinely exciting to contribute to.\n\nHappy to share my repo or hop on a 10-min chat if you're looking for a %s.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Startup, c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s (%s)", c.projTitle(c.subjTag()), c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s—super thoughtful approach for %s teams.\n\n%s On my side, debugging low-level behavior in %s taught me what breaks outside toy demos.\n\nIf an extra %s pair of hands could help right now, I'd love a brief chat.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.credLine()+", "+lowercaseFirst(c.projSentence(false)), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Note from a fellow %s builder — %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nAdmired the craft behind how %s %s.\n\n%s %s Building developer software in %s is what keeps me up experimenting, so %s stood out right away.\n\nWould love to send over the code or grab 10-15 mins with the team.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Startup, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Appreciated how %s built this (%s)", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nChecking out %s, seeing how you %s felt refreshingly pragmatic.\n\n%s Working hands-on with %s gave me a clear appreciation for the kind of engineering discipline your team holds.\n\nIf you have room for a %s, I'd love to share what I built.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Coffee or quick repo chat? (%s)", c.Startup),
			fmt.Sprintf("Hi %s,\n\nStumbled on %s and really liked how you %s.\n\n%s %s I love small teams where engineers own features from design doc to production telemetry.\n\nAny chance you're open to a 10-min chat about a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s's work on %s + quick hello", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s and wanted to reach out directly.\n\n%s Getting deep into %s made it clear how hard those problems are to get right in production.\n\nWould appreciate 10 mins to share my repo or hear where the %s team needs help.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Startup, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Hello from %s (%s -> %s)", c.CandName, c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nBig fan of what %s is shipping—specifically how you %s.\n\n%s %s I want to work somewhere I can learn fast and push meaningful %s code from week one.\n\nCould I share my work for a %s spot?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // fellow %s tinkerer", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nSeeing %s %s immediately resonated with projects I build on weekends.\n\n%s %s That overlap in %s makes %s one of the few places I truly want to build.\n\nOpen to a relaxed 10-min chat this week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Startup, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Loved how %s solved %s", c.Startup, c.subjTag()),
			fmt.Sprintf("Hi %s,\n\nHow %s %s is genuinely neat engineering.\n\n%s Building in %s forced me to care deeply about latency, clarity, and good developer ergonomics.\n\nIf you're bringing on a %s soon, I'd love to pass along the repo.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s engineering", c.CandName, c.Startup),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s—great timing because I just wrapped a related build.\n\n%s %s Would love to contribute that %s focus on a high-ownership team like %s.\n\nUp for a quick 10-minute call?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Startup, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick hello + %s (%s)", c.projTitle("build"), c.Startup),
			fmt.Sprintf("Hi %s,\n\nReading how %s %s got me curious about your engineering stack.\n\n%s Debugging real %s workloads gave me confidence jumping into unfamiliar systems quickly.\n\nIf a %s could help move tickets faster, let's chat for 10 mins.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Rooting for %s — %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nWhat caught my eye about %s is how you %s without adding unnecessary bloat.\n\n%s %s I care a lot about clean architecture in %s.\n\nHappy to share what I built or catch up briefly for a %s role.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Inspired by %s's %s work", c.Startup, c.Sector),
			fmt.Sprintf("Hi %s,\n\nSaw %s %s—always energizing to see Indian teams building core %s tech cleanly.\n\n%s Sharing code in %s and learning from your engineers sounds like an ideal %s stint.\n\nGot 10 mins this week for a quick intro?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s — %s (%s)", c.Startup, c.Role, c.CandName),
			fmt.Sprintf("Hi %s,\n\nNoticeably crisp engineering at %s around how you %s.\n\n%s %s I'd love to bring that same bias toward shipping and %s curiosity to your team.\n\nCan I send my GitHub repo over?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Sharing %s with the %s team", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nChecked out how %s %s and felt an instant pull toward the space.\n\n%s Shipping real tooling in %s is my favorite kind of problem.\n\nIf you're open to a %s joining the fold, happy to talk for 10 mins.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Note on %s + %s", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nLiked seeing how %s %s.\n\n%s %s Combining practical %s chops with fast iteration is what I enjoy most.\n\nWould you be up for a quick 10-min chat about a %s opening?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
}

// -----------------------------------------------------------------------------
// TONE 2B: Warm Peer — Compact (16 distinct angles, ~45-65 words)
// -----------------------------------------------------------------------------
var warmPeerCompactTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick note on %s + %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nReally liked how %s %s.\n\n%s Happy to share the repo or grab a 10-min chat for a %s role.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s—really smart engineering.\n\n%s Would love to chat for 10 mins if you need a %s.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Fellow %s builder — %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nAdmired how %s %s.\n\n%s Mind if I share the repo for a %s opening?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Hello from %s (%s)", c.CandName, c.Startup),
			fmt.Sprintf("Hi %s,\n\nEnjoyed digging into how %s %s.\n\n%s Open to a casual 10-min call about pitching in as a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Liked %s's approach (%s)", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s,\n\nHow %s %s is super clean.\n\n%s I'd love to send my %s code if you're hiring interns.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick hello — %s", c.Startup),
			fmt.Sprintf("Hi %s,\n\nRespected how %s %s.\n\n%s Got 10 mins this week to talk %s engineering?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s & %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s,\n\nSeeing %s %s caught my eye.\n\n%s Can I pass along my repo for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Note for the %s team", c.Startup),
			fmt.Sprintf("Hi %s,\n\nBig fan of how %s %s.\n\n%s Any room for a hands-on %s on the team?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // quick intro", c.Startup),
			fmt.Sprintf("Hi %s,\n\nReally sharp work at %s—especially how you %s.\n\n%s Happy to share a repo link or chat briefly.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Building in %s — %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nNoticed %s %s.\n\n%s Would love to connect over a quick 10-min intro.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s's stack (%s)", c.Startup, c.CandName),
			fmt.Sprintf("Hi %s,\n\nSaw how %s %s.\n\n%s Open to a curious %s joining for a sprint?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s (%s)", c.Startup, c.stackToken(), c.CandName),
			fmt.Sprintf("Hi %s,\n\nLiked seeing %s %s in %s.\n\n%s Care to take a peek at the repo?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Chatting %s — %s", c.stackToken(), c.Startup),
			fmt.Sprintf("Hi %s,\n\nEnjoyed seeing how %s %s.\n\n%s Could I grab 10 mins to hear about upcoming %s work?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s hello", c.CandName, c.Startup),
			fmt.Sprintf("Hi %s,\n\nPragmatic setup at %s—loved how you %s.\n\n%s Happy to share notes or hop on a short call.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick %s note — %s", c.Sector, c.Startup),
			fmt.Sprintf("Hi %s,\n\nChecked out %s and how you %s.\n\n%s Looking for a %s role—worth a brief chat?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s build + %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s,\n\nReally cool how %s %s.\n\n%s Would love to connect for 10 mins if you're hiring.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
}

// -----------------------------------------------------------------------------
// TONE 3A: Short 3-Liner — Standard (16 distinct angles, ~75-100 words)
// -----------------------------------------------------------------------------
var short3LinerStandardTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s — %s (%s)", c.Startup, c.projTitle(c.subjTag()), c.CandName),
			fmt.Sprintf("Hi %s, saw how %s %s—solid engineering in %s.\n\n%s %s %s\n\nCould I share the repo or grab 10 mins for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.credSuffix(), c.overlapClaimClause(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s", c.Startup, c.projTitle(c.subjTag())),
			fmt.Sprintf("Hi %s — noticed %s %s.\n\n%s Debugging production-grade %s code prepared me to contribute cleanly from day one.\n\nOpen to a 10-min chat or reviewing my repo for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s, how %s %s stood out while reviewing %s stacks.\n\n%s %s\n\nHappy to drop the GitHub link or chat for 10 mins about a %s spot.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Short note — %s (%s)", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s, checked out how %s %s.\n\n%s Shipping real %s systems is where I'm strongest right now.\n\nWould you have 10 mins this week to discuss a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s / %s", c.Startup, c.Role),
			fmt.Sprintf("Hi %s — admired that %s %s.\n\n%s %s I enjoy owning reliability-critical %s work end-to-end.\n\nCan I send over code links or book 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s (%s)", c.Startup, c.projTitle(c.stackToken()), c.CandName),
			fmt.Sprintf("Hi %s, saw %s %s in the %s space.\n\n%s My focus on %s matches what your engineers run daily.\n\nOpen to a quick 10-min intro for a %s stint?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s %s", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s, catching how %s %s made me reach out right away.\n\n%s %s\n\nCould I share the repo or steal 10 mins for a %s conversation?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s — clean design behind how %s %s.\n\n%s Working directly in %s gives me a fast ramp on your codebase.\n\nAny interest in a 10-min call for a %s opening?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("3 lines on %s + %s", c.Startup, c.CandName),
			fmt.Sprintf("Hi %s, noticed %s %s.\n\n%s %s\n\nWould love to send the repo or chat 10 mins if you're adding a %s.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s -> %s team", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s, liked seeing how %s %s.\n\n%s I build directly in %s and keep tests/benchmarks tight.\n\nOpen to sharing 10 mins about a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s (%s) — %s", c.Startup, c.stackToken(), c.projTitle("Intro")),
			fmt.Sprintf("Hi %s, dug into how %s %s.\n\n%s %s\n\nHappy to forward a short repo walkthrough if you're open to a %s.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s (%s)", c.Startup, c.Role, c.CandName),
			fmt.Sprintf("Hi %s — sharp engineering at %s on how you %s.\n\n%s Looking to ship production %s code with a small team.\n\nCan we grab 10 mins next week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Engineering intro — %s", c.Startup),
			fmt.Sprintf("Hi %s, saw %s %s while researching %s.\n\n%s %s\n\nMind if I send the repo for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.Sector, c.projSentence(false), c.credSuffix(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s + %s", c.Startup, c.stackToken(), c.CandName),
			fmt.Sprintf("Hi %s, seeing %s %s stood out.\n\n%s My hands-on %s work aligns directly with your stack.\n\nOpen to a brief 10-min chat?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Quick pitch — %s x %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s, noticed %s %s.\n\n%s %s I focus on practical, benchmarked %s software.\n\nWorth a 10-min call for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.credSuffix(), c.stackToken(), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s | %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s — loved how %s %s.\n\n%s I can hit the ground running in %s right away.\n\nCould I share the repo or grab 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(false), c.stackToken(), c.CandName)
	}},
}

// -----------------------------------------------------------------------------
// TONE 3B: Short 3-Liner — Compact (16 distinct angles, ~40-60 words)
// -----------------------------------------------------------------------------
var short3LinerCompactTemplates = []templateEntry{
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: %s", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s — noticed %s %s.\n\n%s\n\nOpen to a 10-min chat for a %s role?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s, saw %s %s.\n\n%s\n\nCan I share the repo for a %s spot?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s — %s", c.Startup, c.CandName),
			fmt.Sprintf("Hi %s, liked how %s %s.\n\n%s\n\nWorth 10 mins this week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s — sharp work seeing %s %s.\n\n%s\n\nHiring a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s (%s)", c.Startup, c.projTitle(c.stackToken())),
			fmt.Sprintf("Hi %s, noticed %s %s.\n\n%s\n\nHappy to send code links over.\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("3 lines — %s", c.Startup),
			fmt.Sprintf("Hi %s, saw %s %s.\n\n%s\n\nGot 10 mins for a %s intro?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s // %s", c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s — impressed %s %s.\n\n%s\n\nCould I share my GitHub?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s engineering", c.Startup),
			fmt.Sprintf("Hi %s, noticed %s %s.\n\n%s\n\nOpen to a brief chat on %s work?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s -> %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s, checked out how %s %s.\n\n%s\n\nFree for a 10-min call?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s | %s", c.Startup, c.Role),
			fmt.Sprintf("Hi %s, loved how %s %s.\n\n%s\n\nRoom for a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Re: %s", c.Startup),
			fmt.Sprintf("Hi %s — saw %s %s.\n\n%s\n\nCan I drop the repo link?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s x %s (%s)", c.CandName, c.Startup, c.stackToken()),
			fmt.Sprintf("Hi %s, dug into how %s %s.\n\n%s\n\n10-min chat this week?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s: quick repo", c.Startup),
			fmt.Sprintf("Hi %s, neat approach seeing %s %s.\n\n%s\n\nNeed a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s / %s", c.projTitle(c.stackToken()), c.Startup),
			fmt.Sprintf("Hi %s — noticed %s %s.\n\n%s\n\nChat for 10 mins?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("%s + %s", c.CandName, c.Startup),
			fmt.Sprintf("Hi %s, seeing how %s %s clicked.\n\n%s\n\nShare my repo?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.CandName)
	}},
	{func(c draftContext, h string) (string, string) {
		return fmt.Sprintf("Short pitch: %s", c.Startup),
			fmt.Sprintf("Hi %s, admired how %s %s.\n\n%s\n\nOpen to a %s?\n\nBest,\n%s",
				c.FirstName, c.Startup, h, c.projSentence(true), c.Role, c.CandName)
	}},
}
