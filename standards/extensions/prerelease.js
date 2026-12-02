// Antora extension: marks the versions it lists as prereleases, so Antora
// takes another version as the latest: the site opens on it, and an xref with
// no version goes to it. Without it, Antora picks the version that sorts last
// (goal over current or next, say). The playbook maps branches to versions,
// so a component's antora.yml can't say it. See standards/README.md.
//
// Playbook:
//   antora:
//     extensions:
//     - require: ./standards/extensions/prerelease.js   # relative to the playbook
//       versions: [goal]
//       components: [manual]   # optional: only these components (default: all)
'use strict'

function register ({ config }) {
  const versions = list(config.versions, 'versions')
  if (!versions.size) throw new Error('prerelease.js needs `versions`: the versions to mark as prereleases')
  const components = config.components == null ? null : list(config.components, 'components')
  this.once('contentAggregated', ({ contentAggregate }) => {
    for (const descriptor of contentAggregate) {
      if (components && !components.has(descriptor.name)) continue
      if (versions.has(String(descriptor.version))) descriptor.prerelease = true
    }
  })
}

// list returns value, a list of names, as a Set, or fails naming the key.
function list (value, key) {
  if (value == null) return new Set()
  if (!Array.isArray(value) || !value.every((name) => typeof name === 'string' || typeof name === 'number')) {
    throw new Error(`prerelease.js: \`${key}\` must be a list of names`)
  }
  return new Set(value.map(String))
}

module.exports = { register }
