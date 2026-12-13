// Puppeteer (mmdc's peer, for standards/extensions/diagrams.js) never downloads a
// browser on install: diagrams render with the kit's headless Chrome or
// $JAM_BROWSER (scripts/manual-browser.sh). See metafore/books/architecture/manual-diagrams.md.
module.exports = { skipDownload: true }
