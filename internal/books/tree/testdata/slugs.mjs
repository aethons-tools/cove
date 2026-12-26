// Regenerates slugs.json: each run is slugged with one BananaSlug.
// Run: node internal/books/tree/testdata/slugs.mjs > internal/books/tree/testdata/slugs.json
import GithubSlugger from '../../../../web/app/node_modules/github-slugger/index.js'

const runs = [
  ['Hello, World!', 'What is this?', 'a_b-c', 'A (b) [c] {d} <e> & f; g: h'],
  ['  leading', 'trailing  ', 'double  space', 'tab\there', ' both '],
  ['Café', 'Straße', 'İstanbul', 'ΣΑΣ', 'ΑΣ ΣΑ', '日本語 テスト', 'é combining', 'emoji 😀 ok', '© copyright', 'a · b', 'a – b'],
  ['a²b¹c½dⅫe'],
  ['Intro', 'Intro', 'Intro'],
  ['Intro-1', 'Intro', 'Intro'],
  ['Intro', 'Intro-1', 'Intro'],
  [''],
  ['', ''],
  ['---', '--', 'a - b', 'a--b'],
  ['Usage', 'usage', 'USAGE'],
  ['日Σ', 'ªΣ', 'ΑΣª', 'ʰΣ', 'Α\u00adΣ', 'Α\u0387Σ', 'Α’Σ'],
  ['Ⓐ x', '🅰 x'],
]

const out = runs.map((texts) => {
  const s = new GithubSlugger()
  return { texts, slugs: texts.map((t) => s.slug(t)) }
})
console.log(JSON.stringify(out, null, 1))
