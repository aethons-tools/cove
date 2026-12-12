import assert from 'node:assert/strict'
import fs from 'node:fs'
import { describe, test } from 'node:test'

// book.css's themes: each :root rule's custom properties, light first.
const css = fs.readFileSync(new URL('../ui/book.css', import.meta.url), 'utf8')
const themes = [...css.matchAll(/:root(?:\[data-theme=dark\]|:not\(\[data-theme=light\]\))?\{([^}]*)\}/g)]
  .map((m) => Object.fromEntries(m[1].split(';').filter((d) => d.startsWith('--')).map((d) => d.split(':'))))

// contrast is the WCAG 2 contrast ratio of two #rgb or #rrggbb colors.
function contrast (a, b) {
  const lum = (hex) => {
    if (hex.length === 4) hex = '#' + [...hex.slice(1)].map((c) => c + c).join('')
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
      .map((c) => c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b
  }
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

describe('book.css', () => {
  test('has a light theme and the dark theme twice, alike', () => {
    assert.equal(themes.length, 3)
    assert.deepEqual(themes[1], themes[2])
  })

  for (const [name, t] of [['light', themes[0]], ['dark', themes[1]]]) {
    test(`the request overlay's markers meet WCAG AA in the ${name} theme`, () => {
      // Text: 4.5:1. The page's text on each tint and on new text's highlight,
      // also inside a new block, and a link in new text, which takes the
      // page's text color; each marker's label on its tint.
      for (const [fg, bg] of [['--fg', '--new-bg'], ['--fg', '--new-mark'], ['--fg', '--old-bg'], ['--new-fg', '--new-bg'], ['--old-fg', '--old-bg']]) {
        assert.ok(contrast(t[fg], t[bg]) >= 4.5, `${fg} on ${bg}: ${contrast(t[fg], t[bg]).toFixed(2)}`)
      }
      // Borders: 3:1 against the page and the marker's tint.
      for (const [line, bg] of [['--new-line', '--bg'], ['--new-line', '--new-bg'], ['--old-line', '--bg'], ['--old-line', '--old-bg']]) {
        assert.ok(contrast(t[line], t[bg]) >= 3, `${line} on ${bg}: ${contrast(t[line], t[bg]).toFixed(2)}`)
      }
    })
  }

  test('styles each kind of marker the overlay writes', () => {
    for (const sel of ['.doc div.overlay-new', '.doc div.overlay-old', '.doc ins.overlay-new', '.doc div.overlay-old>del', '.doc div.overlay-new>.change-nav', '.doc div.overlay-old>.change-nav']) {
      assert.ok(css.includes(sel), sel)
    }
    assert.match(css, /\.doc div\.overlay-old>\.change-nav\{color:var\(--old-fg\)\}/)
    // A link in new text: the page's text color (checked above on --new-mark), not --acc.
    assert.match(css, /\.doc ins\.overlay-new a\{color:inherit;text-decoration:underline\}/)
    assert.match(css, /\.doc ins\.overlay-new\{text-decoration:none;/)
    assert.match(css, /\.doc div\.overlay-old>del\{[^}]*text-decoration:line-through/)
  })
})
