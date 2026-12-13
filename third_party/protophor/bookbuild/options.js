// options.js: cli.js's command line, its options and usage, which the
// protophor command's build and site also parse to fill in what they find
// themselves (src/cli/cli.js).
export const OPTIONS = {
  out: { type: 'string' },
  customer: { type: 'boolean' },
  base: { type: 'string' },
  strict: { type: 'boolean' },
  unmarked: { type: 'string' },
  requests: { type: 'string' },
  root: { type: 'string' },
  tree: { type: 'string' },
  branch: { type: 'string', multiple: true }
}

export const USAGE = '--out <dir> [--customer] [--base <path>] [--strict] [--unmarked show] [--requests <id,…|all>] [--root <repo>] [--tree <version>] [--branch <branch>=<version>...] [<book>...]'
