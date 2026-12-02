'use strict'

// relatedSites splits the playbook's site.keys.related_sites,
// "Name=https://…;Other=https://…", into [{ name, url }] for the header.
// An entry without a name or a url is skipped.
module.exports = (value) =>
  typeof value !== 'string'
    ? []
    : value
      .split(';')
      .map((entry) => {
        const at = entry.indexOf('=')
        return at < 0 ? {} : { name: entry.slice(0, at).trim(), url: entry.slice(at + 1).trim() }
      })
      .filter(({ name, url }) => name && url)
