package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// Tests for latex.go: a formula in an answer drawn from its TeX, not printed
// as TeX.

// physicsAnswer is the answer the owner sent a screenshot of (2026-12-11),
// rebuilt from what was on screen: every formula in it reached the terminal
// as raw TeX, and the "_" of its subscripts became italics.
const physicsAnswer = `Now assume:
- Force depends only on relative position/velocity: $\vec{F}_1 = \vec{f}(\vec{r}_1 - \vec{r}_2, \vec{v}_1 - \vec{v}_2)$
- **Galilean invariance**: physics same in all inertial frames $\Rightarrow$ $\vec{f}$ depends only on $\vec{v}_{rel}$
- For low velocities, expand: $\vec{f} \approx \vec{f}_0(\vec{r}_{rel}) + \mathsf{K}(\vec{r}_{rel})\vec{v}_{rel} + \dots$

When mass is constant, $\frac{d\vec{p}}{dt} = m\frac{d\vec{v}}{dt} = m\vec{a}$.

Isolated $N$-body system: total momentum $\vec{P} = \sum_i \vec{p}_i$ conserved.
$$
\frac{d\vec{P}}{dt} = \sum_i \frac{d\vec{p}_i}{dt} = \sum_i \vec{F}_i = 0
$$
where $\vec{F}_i = \sum_{j \neq i} \vec{F}_{ij}$ (force on $i$ from $j$).

Pairwise forces: $\vec{F}_{ij} = -\vec{F}_{ji}$ for all $i,j$ $\iff$ $\sum_i \vec{F}_i = 0$ identically.

| Law | Fundamental Origin |
|---|---|
| 2nd | **Definition** of force as $\dot{\vec{p}}$; Galilean invariance $\Rightarrow$ $F=m\vec{a}$ |
`

func TestAFormulaIsDrawnNotPrintedAsTeX(t *testing.T) {
	out := renderAnswer(physicsAnswer, 120)
	for _, want := range []string{
		"F₁ = f(r₁ - r₂, v₁ - v₂)",
		"frames ⇒ f depends only on vᵣₑₗ",
		"f ≈ f₀(rᵣₑₗ) + K(rᵣₑₗ)vᵣₑₗ + …",
		"dp/dt = m(dv/dt) = ma.",
		"total momentum P = ∑ᵢ pᵢ conserved.",
		"\n    dP/dt = ∑ᵢ dpᵢ/dt = ∑ᵢ Fᵢ = 0\n", // displayed, and set in
		"where Fᵢ = ∑_(j≠i) Fᵢⱼ (force on i from j).",
		"Fᵢⱼ = -Fⱼᵢ for all i,j ⇔ ∑ᵢ Fᵢ = 0 identically.",
		"force as ṗ; Galilean invariance ⇒ F=ma",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not in the answer:\n%s", want, out)
		}
	}
	for _, raw := range []string{`\vec`, `\frac`, `\sum`, `\Rightarrow`, "$", "{", "}"} {
		if strings.Contains(out, raw) {
			t.Errorf("%q reached the screen:\n%s", raw, out)
		}
	}
}

func TestTeXIsDrawnInUnicode(t *testing.T) {
	for _, c := range []struct{ tex, want string }{
		{`E = mc^2`, "E = mc²"},
		{`x^{n+1}`, "xⁿ⁺¹"},
		{`a_{ij}`, "aᵢⱼ"},
		{`\sum_{i=1}^{n} i`, "∑ᵢ₌₁ⁿ i"},
		{`x = \frac{-b \pm \sqrt{b^2-4ac}}{2a}`, "x = (-b ± √(b²-4ac))/2a"},
		{`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`, "∫₀^∞ e^(-x²) dx = √π/2"},
		{`\frac{1}{2}mv^2`, "½mv²"},
		{`90^\circ`, "90°"},
		{`f'(x) = f^{\prime}(x)`, "f'(x) = f′(x)"},
		{`\alpha \in \mathbb{R}, \forall \epsilon > 0`, "α ∈ ℝ, ∀ ε > 0"},
		{`\lim_{x \to 0} \frac{\sin x}{x} = 1`, "lim_(x→0) (sin x)/x = 1"},
		{`\sin\theta \cos\theta`, "sin θ cos θ"},
		{`a \neq b \leq c \approx d \equiv e`, "a ≠ b ≤ c ≈ d ≡ e"},
		{`A \Rightarrow B \iff C \implies D`, "A ⇒ B ⇔ C ⇒ D"},
		{`\left( \frac{a}{b} \right)`, "( a/b )"},
		{`\hat{x}, \bar{y}, \tilde{z}, \dot{q}, \ddot{q}`, "x\u0302, y\u0304, z\u0303, q\u0307, q\u0308"},
		{`\overline{AB}`, "A̅B̅"},
		{`\text{if } x > 0`, "if x > 0"},
		{`\mathbf{F} = m\mathbf{a}`, "<b>F</b> = m<b>a</b>"},
		{`\dot{\vec{p}} = \vec{F}_{ij}`, "<b>p\u0307</b> = <b>F</b>ᵢⱼ"},
		{`m\frac{d\vec{v}}{dt}`, "m(d<b>v</b>/dt)"},
		{`\sqrt[3]{8} = 2`, "∛8 = 2"},
		{`\not\in \not= \not\subset`, "∉ ≠ ⊂\u0338"},
		{`\begin{pmatrix} a & b \\ c & d \end{pmatrix}`, "( a b\nc d )"},
		{`x &= 1 \\ y &= 2`, "x = 1\ny = 2"},
		{`\binom{n}{k}`, "C(n, k)"},
		{`\$5 \% \{x\}`, "$5 % {x}"},
		{`\mathcal{L} = T - V`, "ℒ = T - V"},
		{`x \mapsto x^2 \quad x \in \mathbb{N}`, "x ↦ x²   x ∈ ℕ"},
		{`\unknowncommand{x} + 1`, `\unknowncommand{x} + 1`},
		{`\nabla \cdot \vec{E} = \frac{\rho}{\varepsilon_0}`, "∇ · <b>E</b> = ρ/ε₀"},
		{`\sqrt{\vec{x}}`, "√<b>x</b>"},
	} {
		got := strings.NewReplacer(texBoldOn, "<b>", texBoldOff, "</b>").Replace(texToText(c.tex))
		if got != c.want {
			t.Errorf("%s\n  got: %q\n want: %q", c.tex, got, c.want)
		}
	}
}

// A DOLLAR SIGN IS USUALLY MONEY OR A SHELL VARIABLE in a coding assistant's
// answer, and a formula is never looked for inside code.
func TestADollarThatIsNotMathsIsLeftAsWritten(t *testing.T) {
	for _, in := range []string{
		"it costs $5 and $10",
		"between $5-$10 a month",
		"price: $5_000 to $10_000",
		"echo $HOME/$USER and $PATH:$GOPATH",
		"run `echo $x_1$` and `$$a_b$$`",
		"a lone $ sign, and $$$ too",
		"$ npm install",
		`an escaped \$x\$ stays`,
	} {
		want := assistantLabel + in
		if in == `an escaped \$x\$ stays` {
			want = assistantLabel + "an escaped $x$ stays"
		}
		if strings.HasPrefix(in, "run `") {
			want = assistantLabel + "run echo $x_1$ and $$a_b$$"
		}
		if got := renderAnswer(in, 200); got != want {
			t.Errorf("changed a dollar that is not maths:\n   in: %q\n  got: %q\n want: %q", in, got, want)
		}
	}

	fence := "```sh\necho $HOME\n$$\n\\frac{a}{b}\n$$\n```"
	if got, want := renderAnswer(fence, 80), strings.TrimSpace(assistantLabel)+"\n"+fence; got != want {
		t.Errorf("a formula was looked for inside a code block:\n%s", got)
	}
}

func TestAFormulaIsFoundHoweverItIsWritten(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`inline $x^2$ here`, "x² here"},
		{`inline \(x^2\) here`, "x² here"},
		{`inline \[x^2\] here`, "x² here"},
		{`inline $$x^2$$ here`, "x² here"},
		{"$$x^2$$", "\n    x²"},
		{"\\[\nx^2\n\\]", "\n    x²"},
		{"$$\nx^2\n$$.", "\n    x²."},
		{"## Newton's $F = ma$", "F = ma"},
		{"**so $F_{net} = 0$**", "so Fₙₑₜ = 0"},
		{"$x_{\\alpha} + y_{qz}$", "x_α + y_(qz)"},
		{"> quoted $\\alpha$", "α"},
		// Still streaming: the block has not closed, and is drawn as far as it has come.
		{"$$\n\\frac{a}{b} =", "\n    a/b ="},
	} {
		got := renderAnswer(c.in, 80)
		if !strings.Contains(got, c.want) {
			t.Errorf("%q\n  got: %q\n want it to contain %q", c.in, got, c.want)
		}
		if strings.ContainsAny(got, "\\^$") {
			t.Errorf("%q: TeX reached the screen: %q", c.in, got)
		}
	}
}

// The underscores of a subscript were read as emphasis, which is the half of
// the bug that made the owner's screenshot unreadable rather than just raw.
func TestASubscriptIsNotEmphasis(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		out := renderAnswer(`Pairwise: $\vec{F}_{ij} = -\vec{F}_{ji}$ for all $i,j$.`, 100)
		if italic := regexp.MustCompile(`\x1b\[(3|[0-9;]*;3)(;[0-9;]*)?m`); italic.MatchString(out) {
			t.Errorf("part of a formula is in italics: %q", out)
		}
		if got, want := ansi.Strip(out), assistantLabel+"Pairwise: Fᵢⱼ = -Fⱼᵢ for all i,j."; got != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
		// The vector in bold steel, its subscript and the rest in steel.
		bold, _ := sgrAround(mdStyles[penMathBold])
		plain, _ := sgrAround(mdStyles[penMath])
		if bold == plain || !strings.Contains(out, bold+"F") || !strings.Contains(out, plain+"ᵢⱼ = -") {
			t.Errorf("the formula is not drawn in the maths pens: %q", out)
		}
		if strings.ContainsAny(out, texBoldOn+texBoldOff) {
			t.Errorf("a bold mark reached the screen: %q", out)
		}
	})
}

// The same hostile-input bound as TestALineBuiltToBeSlowIsNot, for the
// characters a formula is looked for at.
func TestAFormulaBuiltToBeSlowIsNot(t *testing.T) {
	const n = 80000
	limit := 2500 * time.Millisecond
	if raceEnabled {
		limit *= 10
	}
	for _, h := range []struct{ name, doc string }{
		{"dollars, no closer", strings.Repeat("$a ", n)},
		{"double dollars, no closer", strings.Repeat("$$a ", n)},
		{"dollars and backticks", strings.Repeat("$a`", n)},
		{"open parens", strings.Repeat(`\(a `, n)},
		{"open brackets", strings.Repeat(`\[a `, n)},
		{"nested braces", "$" + strings.Repeat("{", 4*n) + "x" + strings.Repeat("}", 4*n) + "$"},
		{"nested commands", "$" + strings.Repeat(`\vec`, n) + "x$"},
		{"roots never closed", "$" + strings.Repeat(`\sqrt[`, n) + "$"},
		{"text never closed", "$" + strings.Repeat(`\text{`, n) + "$"},
		{"scripts", "$" + strings.Repeat("x^_", n) + "$"},
		{"a display never closed", "$$\n" + strings.Repeat(`\frac{a}{b} `, n/4)},
		{"display lines", strings.Repeat("$$\nx\n$$\n", n/4)},
	} {
		start := time.Now()
		out := renderAnswer(h.doc, 80)
		took := time.Since(start)
		if out == "" {
			t.Errorf("%s: drew nothing", h.name)
		}
		if took > limit {
			t.Errorf("%s: %d bytes took %v to draw (limit %v)", h.name, len(h.doc), took, limit)
		}
		t.Logf("%-26s %7d bytes  %v", h.name, len(h.doc), took.Round(time.Millisecond))
	}
}

// A "|" inside a formula is an absolute value, not a column. The row below is
// the one from the owner's first live check (2026-12-11): it was cut in two,
// with "\mathbf{r}_{ij}" drawn raw in a column of its own.
func TestABarInsideAFormulaDoesNotSplitATableCell(t *testing.T) {
	table := "| Law | Input | Step |\n|---|---|---|\n" +
		`| 3rd | pairwise $V_{ij}(|\mathbf{r}_{ij}|)$ | \(|x|\) |` + "\n"
	if got := splitRow(`| 3rd | pairwise $V_{ij}(|\mathbf{r}_{ij}|)$ | \(|x|\) |`); len(got) != 3 {
		t.Fatalf("the row splits into %d cells, want 3: %q", len(got), got)
	}
	out := renderAnswer(table, 100)
	if !strings.Contains(out, "pairwise Vᵢⱼ(|rᵢⱼ|)") || !strings.Contains(out, "│ |x| ") {
		t.Errorf("the formulas are not whole in their cells:\n%s", out)
	}
	if strings.ContainsAny(out, `\$`) {
		t.Errorf("TeX reached the screen:\n%s", out)
	}
	// A bar outside a formula still divides, and a price is still not maths.
	if got := splitRow("| $5 | a | b $10 |"); len(got) != 3 {
		t.Errorf("a row with prices splits into %d cells, want 3: %q", len(got), got)
	}
}
