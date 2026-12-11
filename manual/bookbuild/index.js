// The book build's module interface (book-build.adoc): catalog() reads a
// Markdown book, render() turns one of its pages into HTML, and
// compareBook() finds goal's changes in a book (changes/compare.js).
export { catalog } from './catalog.js'
export { render } from './render.js'
export { compareBook } from './changes/compare.js'
