package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// AN ANSWER'S MATHS WAS DRAWN AS THE TEX IT WAS WRITTEN IN.
//
// Models write formulas in LaTeX -- "$\vec{F} = m\vec{a}$", a "$$" block for
// a displayed equation -- because that is what a chat page typesets. A
// terminal typesets nothing, so the reader got the source: backslashes,
// braces and dollar signs, and worse, the "_" of every subscript was read as
// markdown emphasis, so "$\vec{F}_{ij} = -\vec{F}_{ji}$" came out with half
// of it in italics and two underscores gone. FOUND 2026-12-11 by the owner,
// with a screenshot of a physics answer that could not be read.
//
// What is drawn instead is the formula in Unicode, which is how maths is
// written in plain text anyway: Fᵢⱼ = -Fⱼᵢ, dp/dt, ∑ᵢ, ⇒, x², √(x+1), with a
// vector in bold (see texBoldOn for why not an arrow over it). It
// is not a typesetter. A fraction is "a/b", a matrix is its rows, and a
// command it does not know is left exactly as written so nothing the model
// said is lost.
//
// Like the rest of markdown.go it is one pass, bounded in depth and in how far
// it looks ahead, because the answer being streamed is drawn again for every
// token. It writes only ASCII spaces (see mdLine for why) and never a newline
// except where the TeX had a "\\" line break.

// texBoldOn and texBoldOff mark where a vector -- \vec, \mathbf, \bm -- begins
// and ends in what texToText returns; the renderer draws what lies between
// them in bold (mathRuns) and never draws the marks themselves. Two
// characters from the private use area, which no formula is written in.
//
// A VECTOR IS BOLD, NOT AN ARROW. The first version put U+20D7 (a combining
// arrow) over the letter, which is the notation the TeX asks for. No
// monospace font on Ubuntu has that character: VTE drew it from a
// proportional fallback, to the right of its letter and over the next one, so
// "dp/dt" had its arrow on the slash. SEEN 2026-12-11 in a real VTE render in
// the owner's font. Bold is how printed physics writes a vector anyway.
const (
	texBoldOn  = "\ue000"
	texBoldOff = "\ue001"
)

// texMaxDepth bounds nesting: braces, and commands whose argument is another
// command. Past it braces are invisible and arguments are single characters.
const texMaxDepth = 32

// texOptMax is how far "\sqrt[" or "\\[" looks for its "]". An optional
// argument is a few characters; an unbounded look would make a line of
// "\sqrt[" quadratic.
const texOptMax = 16

// texToText draws a formula's TeX source as Unicode text.
func texToText(src string) string {
	c := texConv{s: src}
	var b strings.Builder
	b.Grow(len(src))
	c.seq(&b, false)
	out := b.String()
	if strings.IndexByte(out, '\n') < 0 {
		return strings.TrimSpace(out)
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "\n")
}

type texConv struct {
	s     string
	i     int
	depth int
}

// space writes one space, never two and never first: TeX ignores the spaces
// in a formula, the reader is helped by the ones the writer put there.
func space(b *strings.Builder) {
	if n := b.Len(); n > 0 && b.String()[n-1] != ' ' && b.String()[n-1] != '\n' {
		b.WriteByte(' ')
	}
}

// seq converts until the end, or -- inside a group -- until its "}", which it
// leaves for the caller.
func (c *texConv) seq(b *strings.Builder, inGroup bool) {
	skipped := 0 // braces opened past texMaxDepth: drawn as nothing, closed by their own "}"
	for c.i < len(c.s) {
		ch := c.s[c.i]
		switch ch {
		case '}':
			if skipped > 0 {
				skipped--
				c.i++
				continue
			}
			if inGroup {
				return
			}
			c.i++ // a stray close
		case '{':
			c.i++
			if c.depth >= texMaxDepth {
				skipped++
				continue
			}
			c.depth++
			c.seq(b, true)
			c.depth--
			if c.i < len(c.s) {
				c.i++
			}
		case '^', '_':
			c.i++
			b.WriteString(texScript(c.arg(), ch == '^'))
		case '\\':
			c.command(b)
		case '&':
			c.i++ // an alignment point, or a matrix's column break
			space(b)
		case '$':
			c.i++ // a dollar sign left inside the maths
		case '~', ' ', '\t', '\r', '\n':
			c.i++
			space(b)
		default:
			_, n := utf8.DecodeRuneInString(c.s[c.i:])
			b.WriteString(c.s[c.i : c.i+n]) // the bytes as they were, even broken ones
			c.i += n
		}
	}
}

// arg reads one argument: a group, a command, or one character.
func (c *texConv) arg() string {
	for c.i < len(c.s) && c.s[c.i] == ' ' {
		c.i++
	}
	if c.i >= len(c.s) || c.s[c.i] == '}' {
		return ""
	}
	if c.depth >= texMaxDepth {
		_, n := utf8.DecodeRuneInString(c.s[c.i:])
		a := c.s[c.i : c.i+n]
		c.i += n
		return a
	}
	c.depth++
	defer func() { c.depth-- }()
	var b strings.Builder
	switch c.s[c.i] {
	case '{':
		c.i++
		c.seq(&b, true)
		if c.i < len(c.s) {
			c.i++
		}
	case '\\':
		c.command(&b)
	default:
		_, n := utf8.DecodeRuneInString(c.s[c.i:])
		b.WriteString(c.s[c.i : c.i+n])
		c.i += n
	}
	return strings.TrimSpace(b.String())
}

// rawArg reads an argument as text, not maths: "\text{ if }" keeps its spaces.
func (c *texConv) rawArg() string {
	for c.i < len(c.s) && c.s[c.i] == ' ' {
		c.i++
	}
	if c.i >= len(c.s) {
		return ""
	}
	if c.s[c.i] != '{' {
		_, n := utf8.DecodeRuneInString(c.s[c.i:])
		a := c.s[c.i : c.i+n]
		c.i += n
		return a
	}
	depth := 0
	for j := c.i; j < len(c.s); j++ {
		switch c.s[j] {
		case '\\':
			j++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				a := c.s[c.i+1 : j]
				c.i = j + 1
				return a
			}
		}
	}
	a := c.s[c.i+1:]
	c.i = len(c.s)
	return a
}

// optArg reads "[...]" if it is there and short.
func (c *texConv) optArg() (string, bool) {
	if c.i >= len(c.s) || c.s[c.i] != '[' {
		return "", false
	}
	end := c.i + 1 + texOptMax
	if end > len(c.s) {
		end = len(c.s)
	}
	k := strings.IndexByte(c.s[c.i+1:end], ']')
	if k < 0 {
		return "", false
	}
	a := c.s[c.i+1 : c.i+1+k]
	c.i += k + 2
	return a, true
}

// command reads a command at the backslash and writes what it stands for.
func (c *texConv) command(b *strings.Builder) {
	c.i++
	if c.i >= len(c.s) {
		b.WriteByte('\\')
		return
	}
	j := c.i
	for j < len(c.s) && (c.s[j] >= 'a' && c.s[j] <= 'z' || c.s[j] >= 'A' && c.s[j] <= 'Z') {
		j++
	}
	if j == c.i {
		// A control symbol: a backslash and one character.
		_, n := utf8.DecodeRuneInString(c.s[c.i:])
		sym := c.s[c.i : c.i+n]
		c.i += n
		switch sym {
		case ",", ":", ";", ">", " ":
			space(b)
		case "!", "/":
		case "\\":
			c.optArg() // "\\[2pt]"
			b.WriteByte('\n')
		case "{", "}", "$", "%", "&", "#", "_":
			b.WriteString(sym)
		case "|":
			b.WriteString("‖")
		default:
			b.WriteString("\\" + sym)
		}
		return
	}
	name := c.s[c.i:j]
	c.i = j

	if s, ok := texSymbols[name]; ok {
		b.WriteString(s)
		return
	}
	if texFunctions[name] {
		space(b)
		b.WriteString(name)
		c.spaceBeforeWord(b)
		return
	}
	if texBoldCommands[name] {
		if a := c.arg(); a != "" {
			b.WriteString(texBoldOn + a + texBoldOff)
		}
		return
	}
	if mark, ok := texAccents[name]; ok {
		b.WriteString(texAccent(c.arg(), mark, name == "overline" || name == "underline"))
		return
	}
	switch name {
	case "frac", "dfrac", "tfrac", "cfrac":
		num := c.arg()
		f := texFrac(num, c.arg())
		// "m\frac{dv}{dt}" is m times the fraction, which "mdv/dt" is not.
		if strings.IndexByte(f, '/') >= 0 && texTouches(b.String()) {
			f = "(" + f + ")"
		}
		b.WriteString(f)
	case "binom", "dbinom", "tbinom":
		n := c.arg()
		b.WriteString("C(" + n + ", " + c.arg() + ")")
	case "sqrt":
		root, _ := c.optArg()
		body := c.arg()
		switch strings.TrimSpace(root) {
		case "":
			b.WriteString("√")
		case "3":
			b.WriteString("∛")
		case "4":
			b.WriteString("∜")
		default:
			b.WriteString(texScript(root, true) + "√")
		}
		if texOneGlyph(body) || texEnclosed(body) {
			b.WriteString(body)
		} else {
			b.WriteString("(" + body + ")")
		}
	case "text", "textrm", "textnormal", "textit", "textbf", "texttt", "textsf", "textup", "mbox", "hbox":
		b.WriteString(c.rawArg())
	case "mathrm", "mathit", "mathsf", "mathtt", "mathnormal",
		"boxed", "cancel", "bcancel", "xcancel", "underbrace", "overbrace", "displaylines", "ensuremath":
		b.WriteString(c.arg())
	case "operatorname":
		if c.i < len(c.s) && c.s[c.i] == '*' {
			c.i++
		}
		space(b)
		b.WriteString(c.arg())
		c.spaceBeforeWord(b)
	case "mathbb", "mathds", "Bbb":
		b.WriteString(texMapRunes(c.arg(), texDoubleStruck))
	case "mathcal", "mathscr":
		b.WriteString(texMapRunes(c.arg(), texScriptLetters))
	case "mathfrak":
		b.WriteString(c.arg())
	case "overset", "stackrel":
		over := c.arg()
		b.WriteString(c.arg() + texScript(over, true))
	case "underset":
		under := c.arg()
		b.WriteString(c.arg() + texScript(under, false))
	case "xrightarrow", "xleftarrow":
		c.optArg()
		label := c.arg()
		arrow := "→"
		if name == "xleftarrow" {
			arrow = "←"
		}
		b.WriteString(arrow + texScript(label, true))
	case "not":
		for c.i < len(c.s) && c.s[c.i] == ' ' {
			c.i++
		}
		if c.i < len(c.s) && c.s[c.i] == '=' {
			c.i++
			b.WriteString("≠")
			return
		}
		switch a := c.arg(); a {
		case "∈":
			b.WriteString("∉")
		case "":
		default:
			b.WriteString(a + "̸")
		}
	case "left", "right", "middle", "big", "Big", "bigg", "Bigg",
		"bigl", "bigr", "Bigl", "Bigr", "biggl", "biggr", "Biggl", "Biggr", "bigm", "Bigm":
		if c.i < len(c.s) && c.s[c.i] == '.' {
			c.i++ // "\left." is no delimiter at all
		}
	case "begin":
		env := strings.TrimSuffix(c.rawArg(), "*")
		if env == "array" || env == "alignat" {
			c.rawArg() // its column spec
		}
		b.WriteString(texEnvOpen[env])
	case "end":
		b.WriteString(texEnvClose[strings.TrimSuffix(c.rawArg(), "*")])
	case "color":
		c.rawArg()
	case "textcolor", "colorbox":
		c.rawArg()
		b.WriteString(c.arg())
	case "phantom", "hphantom", "vphantom", "label":
		c.rawArg()
	case "tag":
		if c.i < len(c.s) && c.s[c.i] == '*' {
			c.i++
		}
		b.WriteString("  (" + c.rawArg() + ")")
	case "pmod":
		b.WriteString(" (mod " + c.arg() + ")")
	case "limits", "nolimits", "displaystyle", "textstyle", "scriptstyle", "scriptscriptstyle",
		"nonumber", "notag", "noindent", "centering", "hfill", "cr":
	case "quad":
		b.WriteString("  ")
	case "qquad":
		b.WriteString("    ")
	default:
		// Not known: left as written, its arguments too, so nothing the model
		// said is lost.
		b.WriteString("\\" + name)
		for c.i < len(c.s) && c.s[c.i] == '{' {
			b.WriteString("{" + c.rawArg() + "}")
		}
	}
}

// spaceBeforeWord separates a function's name from a word written straight
// after it: "\sin\theta" is "sin θ", not "sinθ".
func (c *texConv) spaceBeforeWord(b *strings.Builder) {
	if c.i < len(c.s) {
		if ch := c.s[c.i]; ch == '\\' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' {
			b.WriteByte(' ')
		}
	}
}

// texScript draws a superscript or subscript: in the Unicode letters for it
// where every character has one (x², F⃗ᵢⱼ, ∑ᵢ₌₁ⁿ), else as "^x" or "_(j≠i)".
func texScript(arg string, sup bool) string {
	arg = strings.ReplaceAll(arg, " ", "")
	if arg == "" {
		return ""
	}
	if sup {
		switch arg {
		case "∘", "°":
			return "°"
		case "†", "*", "∗":
			return arg
		}
		if strings.Trim(arg, "′'") == "" {
			return strings.ReplaceAll(arg, "'", "′") // x^{\prime} is x′
		}
	}
	table, mark := texSubscripts, "_"
	if sup {
		table, mark = texSuperscripts, "^"
	}
	if strings.IndexByte(arg, '\n') < 0 {
		var b strings.Builder
		ok := true
		for _, r := range arg {
			m, found := table[r]
			if !found {
				ok = false
				break
			}
			b.WriteRune(m)
		}
		if ok {
			return b.String()
		}
	}
	if texOneGlyph(arg) || texEnclosed(arg) {
		return mark + arg
	}
	return mark + "(" + arg + ")"
}

// texFrac draws a fraction on one line: dp⃗/dt, (x+1)/2, ½.
func texFrac(num, den string) string {
	if v, ok := texVulgar[num+"/"+den]; ok {
		return v
	}
	return texOperand(num) + "/" + texOperand(den)
}

// texTouches reports whether what was written so far ends in something a
// fraction written next to it would run into: a letter, a digit, a bracket.
func texTouches(out string) bool {
	out = strings.TrimSuffix(out, texBoldOff)
	r, _ := utf8.DecodeLastRuneInString(out)
	if r == utf8.RuneError {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || r == ')' || r == ']' ||
		strings.ContainsRune("⁰¹²³⁴⁵⁶⁷⁸⁹₀₁₂₃₄₅₆₇₈₉′", r)
}

// texOperand puts a fraction's part in brackets if it has an operator in it.
func texOperand(s string) string {
	if s == "" || texEnclosed(s) || !strings.ContainsAny(s, " +-−=±∓×·/÷<>≤≥≈≠,\n") {
		return s
	}
	return "(" + s + ")"
}

// texEnclosed reports whether s is wholly inside one pair of brackets.
func texEnclosed(s string) bool {
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return false
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i < len(s)-1 {
				return false
			}
		}
	}
	return depth == 0
}

// texOneGlyph reports whether s is one character on screen: a letter with
// its accents is one.
func texOneGlyph(s string) bool {
	if strings.HasPrefix(s, texBoldOn) && strings.HasSuffix(s, texBoldOff) {
		s = s[len(texBoldOn) : len(s)-len(texBoldOff)]
	}
	if s == "" {
		return false
	}
	_, rest, _, _ := ansi.FirstGraphemeCluster(s, -1)
	return rest == ""
}

// texAccent puts a combining mark on what it is over: on the last character,
// or -- for a line over or under -- on every one.
func texAccent(s, mark string, each bool) string {
	if s == "" {
		return ""
	}
	if !each {
		// On the letter, not after the mark that ends its bold: "\dot{\vec{p}}".
		if strings.HasSuffix(s, texBoldOff) {
			return s[:len(s)-len(texBoldOff)] + mark + texBoldOff
		}
		return s + mark
	}
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r)
		if r != ' ' && r != 0xe000 && r != 0xe001 && !unicode.Is(unicode.Mn, r) {
			b.WriteString(mark)
		}
	}
	return b.String()
}

func texMapRunes(s string, table map[rune]rune) string {
	var b strings.Builder
	for _, r := range s {
		if m, ok := table[r]; ok {
			r = m
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Tables. Every character here is one column wide in a terminal: the long
// arrows (⟹) are not used because fonts draw them wider than their cell.

var texSymbols = map[string]string{
	// Greek
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε",
	"zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ",
	"lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "omicron": "ο", "pi": "π", "varpi": "ϖ",
	"rho": "ρ", "varrho": "ϱ", "sigma": "σ", "varsigma": "ς", "tau": "τ", "upsilon": "υ",
	"phi": "ϕ", "varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω",
	"Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π",
	"Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",
	// letters and constants
	"ell": "ℓ", "hbar": "ℏ", "hslash": "ℏ", "partial": "∂", "nabla": "∇", "infty": "∞",
	"aleph": "ℵ", "Re": "ℜ", "Im": "ℑ", "wp": "℘", "imath": "ı", "jmath": "ȷ",
	"emptyset": "∅", "varnothing": "∅", "prime": "′", "degree": "°",
	// operators
	"pm": "±", "mp": "∓", "times": "×", "div": "÷", "cdot": "·", "cdotp": "·", "ast": "∗",
	"star": "⋆", "circ": "∘", "bullet": "•", "oplus": "⊕", "ominus": "⊖", "otimes": "⊗",
	"odot": "⊙", "oslash": "⊘", "wedge": "∧", "land": "∧", "vee": "∨", "lor": "∨",
	"cap": "∩", "cup": "∪", "setminus": "∖", "smallsetminus": "∖", "dagger": "†", "ddagger": "‡",
	"amalg": "⨿", "wr": "≀", "neg": "¬", "lnot": "¬",
	"sum": "∑", "prod": "∏", "coprod": "∐", "int": "∫", "iint": "∬", "iiint": "∭",
	"oint": "∮", "bigcup": "⋃", "bigcap": "⋂", "bigvee": "⋁", "bigwedge": "⋀",
	"bigoplus": "⊕", "bigotimes": "⊗", "bigodot": "⊙", "biguplus": "⊎", "bigsqcup": "⊔",
	// relations
	"leq": "≤", "le": "≤", "leqslant": "≤", "geq": "≥", "ge": "≥", "geqslant": "≥",
	"neq": "≠", "ne": "≠", "approx": "≈", "equiv": "≡", "sim": "∼", "simeq": "≃",
	"cong": "≅", "propto": "∝", "ll": "≪", "gg": "≫", "prec": "≺", "succ": "≻",
	"preceq": "⪯", "succeq": "⪰", "doteq": "≐", "asymp": "≍", "models": "⊨",
	"vdash": "⊢", "dashv": "⊣", "perp": "⊥", "parallel": "∥", "mid": "|", "nmid": "∤",
	"subset": "⊂", "subseteq": "⊆", "supset": "⊃", "supseteq": "⊇", "subsetneq": "⊊",
	"supsetneq": "⊋", "in": "∈", "notin": "∉", "ni": "∋", "sqsubseteq": "⊑", "sqsupseteq": "⊒",
	"triangleq": "≜", "coloneqq": "≔", "coloneq": "≔",
	// logic
	"forall": "∀", "exists": "∃", "nexists": "∄", "therefore": "∴", "because": "∵",
	"top": "⊤", "bot": "⊥",
	// arrows
	"to": "→", "rightarrow": "→", "longrightarrow": "→", "leftarrow": "←", "gets": "←",
	"longleftarrow": "←", "leftrightarrow": "↔", "longleftrightarrow": "↔",
	"Rightarrow": "⇒", "Longrightarrow": "⇒", "implies": "⇒", "Leftarrow": "⇐",
	"Longleftarrow": "⇐", "impliedby": "⇐", "Leftrightarrow": "⇔", "Longleftrightarrow": "⇔",
	"iff": "⇔", "mapsto": "↦", "longmapsto": "↦", "uparrow": "↑", "downarrow": "↓",
	"updownarrow": "↕", "Uparrow": "⇑", "Downarrow": "⇓", "nearrow": "↗", "searrow": "↘",
	"nwarrow": "↖", "swarrow": "↙", "hookrightarrow": "↪", "hookleftarrow": "↩",
	"rightleftharpoons": "⇌", "leftrightharpoons": "⇋", "rightharpoonup": "⇀",
	// dots and delimiters
	"cdots": "⋯", "ldots": "…", "dots": "…", "dotsc": "…", "dotsb": "⋯", "vdots": "⋮", "ddots": "⋱",
	"langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋", "lceil": "⌈", "rceil": "⌉",
	"lvert": "|", "rvert": "|", "vert": "|", "lVert": "‖", "rVert": "‖", "Vert": "‖",
	"lbrace": "{", "rbrace": "}", "lbrack": "[", "rbrack": "]", "backslash": "\\",
	// other
	"angle": "∠", "measuredangle": "∡", "triangle": "△", "square": "□", "Box": "□",
	"diamond": "⋄", "checkmark": "✓", "sharp": "♯", "flat": "♭", "natural": "♮",
	"colon": ":", "ldotp": ".", "surd": "√", "S": "§", "P": "¶", "copyright": "©",
	"mod": " mod ", "bmod": " mod ",
}

var texFunctions = map[string]bool{
	"sin": true, "cos": true, "tan": true, "cot": true, "sec": true, "csc": true,
	"arcsin": true, "arccos": true, "arctan": true, "sinh": true, "cosh": true, "tanh": true,
	"coth": true, "log": true, "ln": true, "lg": true, "exp": true, "lim": true,
	"liminf": true, "limsup": true, "max": true, "min": true, "sup": true, "inf": true,
	"det": true, "dim": true, "ker": true, "deg": true, "arg": true, "gcd": true,
	"lcm": true, "Pr": true, "hom": true, "argmax": true, "argmin": true,
}

// texAccents are the combining marks for an accent over (or under) a letter.
var texAccents = map[string]string{
	"hat": "\u0302", "widehat": "\u0302", "tilde": "\u0303", "widetilde": "\u0303",
	"bar": "\u0304", "overline": "\u0305", "underline": "\u0332", "dot": "\u0307",
	"ddot": "\u0308", "dddot": "\u20db", "check": "\u030c", "breve": "\u0306",
	"acute": "\u0301", "grave": "\u0300", "mathring": "\u030a",
}

// texBoldCommands draw their argument in bold: a vector.
var texBoldCommands = map[string]bool{
	"vec": true, "overrightarrow": true, "overleftarrow": true,
	"mathbf": true, "boldsymbol": true, "bm": true, "pmb": true,
}

var texEnvOpen = map[string]string{
	"cases": "{ ", "pmatrix": "(", "bmatrix": "[", "Bmatrix": "{", "vmatrix": "|", "Vmatrix": "‖",
}

var texEnvClose = map[string]string{
	"pmatrix": ")", "bmatrix": "]", "Bmatrix": "}", "vmatrix": "|", "Vmatrix": "‖",
}

var texVulgar = map[string]string{
	"1/2": "½", "1/3": "⅓", "2/3": "⅔", "1/4": "¼", "3/4": "¾", "1/5": "⅕",
	"2/5": "⅖", "3/5": "⅗", "4/5": "⅘", "1/6": "⅙", "5/6": "⅚", "1/8": "⅛",
	"3/8": "⅜", "5/8": "⅝", "7/8": "⅞",
}

var texSuperscripts = map[rune]rune{
	'0': '⁰', '1': '¹', '2': '²', '3': '³', '4': '⁴', '5': '⁵', '6': '⁶', '7': '⁷', '8': '⁸', '9': '⁹',
	'+': '⁺', '-': '⁻', '−': '⁻', '=': '⁼', '(': '⁽', ')': '⁾',
	'a': 'ᵃ', 'b': 'ᵇ', 'c': 'ᶜ', 'd': 'ᵈ', 'e': 'ᵉ', 'f': 'ᶠ', 'g': 'ᵍ', 'h': 'ʰ', 'i': 'ⁱ',
	'j': 'ʲ', 'k': 'ᵏ', 'l': 'ˡ', 'm': 'ᵐ', 'n': 'ⁿ', 'o': 'ᵒ', 'p': 'ᵖ', 'r': 'ʳ', 's': 'ˢ',
	't': 'ᵗ', 'u': 'ᵘ', 'v': 'ᵛ', 'w': 'ʷ', 'x': 'ˣ', 'y': 'ʸ', 'z': 'ᶻ',
	'A': 'ᴬ', 'B': 'ᴮ', 'D': 'ᴰ', 'E': 'ᴱ', 'G': 'ᴳ', 'H': 'ᴴ', 'I': 'ᴵ', 'J': 'ᴶ', 'K': 'ᴷ',
	'L': 'ᴸ', 'M': 'ᴹ', 'N': 'ᴺ', 'O': 'ᴼ', 'P': 'ᴾ', 'R': 'ᴿ', 'T': 'ᵀ', 'U': 'ᵁ', 'V': 'ⱽ', 'W': 'ᵂ',
	'β': 'ᵝ', 'γ': 'ᵞ', 'δ': 'ᵟ', 'θ': 'ᶿ', 'φ': 'ᵠ', 'ϕ': 'ᵠ', 'χ': 'ᵡ', 'ε': 'ᵋ', 'ι': 'ᶥ',
}

var texSubscripts = map[rune]rune{
	'0': '₀', '1': '₁', '2': '₂', '3': '₃', '4': '₄', '5': '₅', '6': '₆', '7': '₇', '8': '₈', '9': '₉',
	'+': '₊', '-': '₋', '−': '₋', '=': '₌', '(': '₍', ')': '₎',
	'a': 'ₐ', 'e': 'ₑ', 'h': 'ₕ', 'i': 'ᵢ', 'j': 'ⱼ', 'k': 'ₖ', 'l': 'ₗ', 'm': 'ₘ', 'n': 'ₙ',
	'o': 'ₒ', 'p': 'ₚ', 'r': 'ᵣ', 's': 'ₛ', 't': 'ₜ', 'u': 'ᵤ', 'v': 'ᵥ', 'x': 'ₓ',
	'β': 'ᵦ', 'γ': 'ᵧ', 'ρ': 'ᵨ', 'φ': 'ᵩ', 'ϕ': 'ᵩ', 'χ': 'ᵪ',
}

var texDoubleStruck = map[rune]rune{
	'C': 'ℂ', 'H': 'ℍ', 'N': 'ℕ', 'P': 'ℙ', 'Q': 'ℚ', 'R': 'ℝ', 'Z': 'ℤ', '1': '𝟙',
}

var texScriptLetters = map[rune]rune{
	'B': 'ℬ', 'E': 'ℰ', 'F': 'ℱ', 'H': 'ℋ', 'I': 'ℐ', 'L': 'ℒ', 'M': 'ℳ', 'R': 'ℛ',
	'e': 'ℯ', 'g': 'ℊ', 'o': 'ℴ',
}

// ---------------------------------------------------------------------------
// Finding the maths in a line of markdown.

// mathScan remembers, for one line, where looking for a closing "$$", "\)" or
// "\]" has already failed: whether one closes does not depend on where its
// opener was, so once none exists past some point no later opener finds one
// either. That keeps a line of a thousand "$$" linear. (A single "$" looks
// only as far as the next "$", which is linear already.)
type mathScan struct {
	noDouble, noParen, noBracket int // -1: not yet known
}

func newMathScan() mathScan { return mathScan{-1, -1, -1} }

// dollarMath reads "$...$" or "$$...$$" at s[i] == '$'.
//
// A DOLLAR SIGN IS USUALLY MONEY OR A SHELL VARIABLE, so these are the rules
// pandoc uses to tell: the opener has no space after it, the closer has none
// before it and no digit after it ("$5 and $10", "$5-$10" are prices). And
// two rules pandoc does not have. The next "$" decides: if it cannot close,
// nothing is opened -- otherwise "$5 and $10 ... $HOME/$USER" is one formula
// from the first dollar to the last, and every dollar sign in it is lost. And
// what looks like a variable name between two dollars ("$HOME/$USER") is not
// maths.
func (m *mathScan) dollarMath(s string, i int) (inner string, end int, ok bool) {
	n := 1
	if i+1 < len(s) && s[i+1] == '$' {
		n = 2
	}
	from := i + n
	if from >= len(s) || s[from] == ' ' || s[from] == '$' {
		return "", 0, false
	}
	failed := &m.noDouble
	if n == 2 && *failed >= 0 && from >= *failed {
		return "", 0, false
	}
	for k := from + 1; k < len(s); k++ {
		if s[k] == '\\' {
			k++ // "\$" inside maths is a dollar sign
			continue
		}
		if s[k] == '`' {
			return "", 0, false // a code span binds tighter than a formula
		}
		if s[k] != '$' {
			continue
		}
		if n == 2 {
			if k+1 < len(s) && s[k+1] == '$' {
				return s[from:k], k + 2, true
			}
			continue
		}
		if s[k-1] == ' ' || k+1 < len(s) && s[k+1] >= '0' && s[k+1] <= '9' {
			return "", 0, false
		}
		inner = s[from:k]
		if looksLikeVariables(inner) {
			return "", 0, false
		}
		return inner, k + 1, true
	}
	if n == 2 {
		*failed = from
	}
	return "", 0, false
}

// looksLikeVariables reports text like "HOME/" or "PATH:" -- names in
// capitals with nothing mathematical about them.
func looksLikeVariables(s string) bool {
	upperRun := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			if i > 0 && s[i-1] >= 'A' && s[i-1] <= 'Z' {
				upperRun = true
			}
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '/', c == '.', c == ':', c == '-':
		default:
			return false
		}
	}
	return upperRun
}

// bracketMath reads "\(...\)" or "\[...\]" at s[i] == '\\'.
func (m *mathScan) bracketMath(s string, i int) (inner string, end int, ok bool) {
	if i+1 >= len(s) {
		return "", 0, false
	}
	closer, failed := `\)`, &m.noParen
	switch s[i+1] {
	case '(':
	case '[':
		closer, failed = `\]`, &m.noBracket
	default:
		return "", 0, false
	}
	from := i + 2
	if *failed >= 0 && from >= *failed {
		return "", 0, false
	}
	k := strings.Index(s[from:], closer)
	if k < 0 {
		*failed = from
		return "", 0, false
	}
	if strings.TrimSpace(s[from:from+k]) == "" || strings.IndexByte(s[from:from+k], '`') >= 0 {
		return "", 0, false
	}
	return s[from : from+k], from + k + 2, true
}

// inlineMath is a formula drawn inside a line: a "\\" in it cannot break the
// line, so it separates.
func inlineMath(src string) string {
	out := texToText(src)
	if strings.IndexByte(out, '\n') >= 0 {
		out = strings.ReplaceAll(out, "\n", "; ")
	}
	return out
}

// mathRuns splits a drawn formula into its plain and its bold stretches,
// calling put for each with whether it is bold. The marks themselves are
// never passed on, and one left unpaired ends or begins nothing worse than
// bold.
func mathRuns(s string, put func(text string, bold bool)) {
	bold := false
	for s != "" {
		k := strings.IndexAny(s, texBoldOn+texBoldOff)
		if k < 0 {
			put(s, bold)
			return
		}
		if k > 0 {
			put(s[:k], bold)
		}
		bold = strings.HasPrefix(s[k:], texBoldOn)
		s = s[k+len(texBoldOn):] // both marks are three bytes
	}
}

// mathBlockOpen reports a line that opens a displayed formula: "$$" or "\[".
func mathBlockOpen(trimmed string) (open, closer string, ok bool) {
	switch {
	case strings.HasPrefix(trimmed, "$$") && (len(trimmed) == 2 || trimmed[2] != '$'):
		return "$$", "$$", true
	case strings.HasPrefix(trimmed, `\[`):
		return `\[`, `\]`, true
	}
	return "", "", false
}

// mathTail reports whether what follows a displayed formula's close on its
// line is only the punctuation that ends a sentence, which stays with it.
func mathTail(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || len(s) == 1 && strings.ContainsAny(s, ".,;:")
}
