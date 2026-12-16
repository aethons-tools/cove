#!/usr/bin/env bash
# seed-plugins.sh — pre-install Claude Code plugin marketplaces and plugins at
# BUILD time (the harness layer, between the kit base and the sealed hardening
# layer), then fold them into the first-boot seed (.init-agent-data/ ->
# /agent-data).
#
# Usage: seed-plugins.sh -m NAME=GITHUB_SOURCE... -p PLUGIN_ID... [-c PLUGIN_ID=COMMIT...]
#   -m  a marketplace: its name and the `claude plugin marketplace add` (GitHub)
#       source, e.g. claude-plugins-official=anthropics/claude-plugins-official
#   -p  a plugin id, name@marketplace, e.g. superpowers@claude-plugins-official
#   -c  the commit Jam resolved a plugin to (40 hex characters)
# The marketplaces and plugins come from the model-spec's claude.plugins, the
# commits from Jam's stored plugin resolutions (internal/harnessinstall
# generates the invocation; ids and commits are validated there to a
# shell-inert alphabet).
#
# `claude plugin install` installs a plugin's current commit and can't be told
# which one, so after the install the script compares each -c plugin's
# gitCommitSha in installed_plugins.json with its expected commit. A plugin
# that moved fails the build with a line naming the plugin and both commits
# (`seed-plugins.sh: plugin ID moved: expected E, installed I`), which Jam reads
# to resolve that plugin again. A plugin with no -c isn't checked.
#
# It also ENABLES exactly these plugins (and declares their marketplaces) in the
# first-boot user settings ($SEED/settings.json, merged over the base image's),
# so interactive sessions — which get no per-run --settings — have them on. It
# never reads the managed settings: the harness stage installs them only AFTER
# this script runs (COV-245), so their update controls never apply to these
# build-time `claude plugin` commands. Plugin enablement follows the
# model-spec, and the headless agent's per-run settings carry it too. The
# baseline preferences (merge-baseline-settings.sh) are merged under this same
# file afterwards and never override the enablement written here.
#
# Why at build time: Claude Code's boot-time auto-installer would otherwise
# clone the marketplace and each enabled plugin at RUNTIME. In the egress-locked
# sandbox that clone must traverse the proxy, and two installer invocations
# racing into the same directory leave it half-written ("could not lock config
# file .git/config: No such file or directory"), so the plugin never installs.
# Provisioning here — on the build host's open network, before the runtime
# egress lock, right after the build-time Claude Code install — means the
# sandbox never clones plugins at runtime and the race cannot occur.
#
# Env overrides (defaults are the real build/runtime paths; tests inject temps):
#   JAM_PLUGIN_BUILD_CFG    throwaway CLAUDE_CONFIG_DIR used for the install
#   JAM_PLUGIN_SEED         first-boot seed dir copied to /agent-data at boot
#   JAM_PLUGIN_RUNTIME_CFG  runtime CLAUDE_CONFIG_DIR the recorded paths resolve to
#   JAM_PLUGIN_RUN_AS       user to run `claude` as via `su -` (empty = inline)
set -euo pipefail

BUILD_CFG="${JAM_PLUGIN_BUILD_CFG:-/tmp/cove-plugin-seed}"
SEED="${JAM_PLUGIN_SEED:-/home/agent/.init-agent-data}"
RUNTIME_CFG="${JAM_PLUGIN_RUNTIME_CFG:-/agent-data}"
RUN_AS="${JAM_PLUGIN_RUN_AS-agent}"

MARKETPLACES=()
PLUGINS=()
COMMITS=()
while [ "$#" -gt 0 ]; do
	case "$1" in
	-m) MARKETPLACES+=("$2"); shift 2 ;;
	-p) PLUGINS+=("$2"); shift 2 ;;
	-c) COMMITS+=("$2"); shift 2 ;;
	*) echo "seed-plugins.sh: unknown argument $1" >&2; exit 2 ;;
	esac
done
if [ "${#PLUGINS[@]}" -eq 0 ]; then
	echo "seed-plugins.sh: no plugins to seed" >&2
	exit 2
fi

rm -rf "$BUILD_CFG"
mkdir -p "$BUILD_CFG"

# Assemble the install as a single command string so it can run under `su -`.
# Values are validated identifiers with no shell metacharacters, so
# single-quoting is sufficient.
steps="export CLAUDE_CONFIG_DIR='$BUILD_CFG';"
for m in "${MARKETPLACES[@]}"; do
	steps="$steps claude plugin marketplace add '${m#*=}';"
done
for p in "${PLUGINS[@]}"; do
	steps="$steps claude plugin install '$p';"
done
steps="$steps claude plugin list"

if [ -n "$RUN_AS" ]; then
	chown -R "$RUN_AS":"$RUN_AS" "$BUILD_CFG"
	su - "$RUN_AS" -c "set -e; $steps"
else
	bash -c "set -e; $steps"
fi

# Check that each plugin with an expected commit installed that commit (see
# header). Every moved plugin is reported before the build fails.
moved=0
for c in "${COMMITS[@]}"; do
	p="${c%%=*}"
	want="${c#*=}"
	got="$(jq -r --arg p "$p" '.plugins[$p][0].gitCommitSha // "none"' "$BUILD_CFG/plugins/installed_plugins.json" 2>/dev/null || echo none)"
	if [ "$got" != "$want" ]; then
		echo "seed-plugins.sh: plugin $p moved: expected $want, installed $got" >&2
		moved=1
	fi
done
if [ "$moved" -ne 0 ]; then
	rm -rf "$BUILD_CFG"
	exit 1
fi

# The CLI records absolute paths in these registries (installLocation /
# installPath). Rewrite the throwaway build dir to the runtime CLAUDE_CONFIG_DIR
# so they resolve once the seed is copied into /agent-data on first boot.
for f in known_marketplaces.json installed_plugins.json; do
	if [ -f "$BUILD_CFG/plugins/$f" ]; then
		sed -i "s#$BUILD_CFG#$RUNTIME_CFG#g" "$BUILD_CFG/plugins/$f"
	fi
done

# Fold the plugin state (marketplace clone, plugin cache, registries) into the
# first-boot seed. entrypoint.sh copies .init-agent-data/. -> /agent-data on a
# fresh state volume, so /agent-data/plugins lands with runtime-correct paths;
# on an existing volume jam-studio-agent merges them in on start
# (internal/pluginsync, COV-745).
mkdir -p "$SEED/plugins"
cp -a "$BUILD_CFG/plugins/." "$SEED/plugins/"
if [ -n "$RUN_AS" ]; then
	chown -R "$RUN_AS":"$RUN_AS" "$SEED/plugins"
fi

rm -rf "$BUILD_CFG"

# Enable the seeded plugins in the first-boot user settings (see header).
settings="$SEED/settings.json"
[ -s "$settings" ] || echo '{}' >"$settings"
enabled='{}'
for p in "${PLUGINS[@]}"; do
	enabled="$(jq -c --arg p "$p" '. + {($p): true}' <<<"$enabled")"
done
markets='{}'
for m in "${MARKETPLACES[@]}"; do
	markets="$(jq -c --arg n "${m%%=*}" --arg r "${m#*=}" '. + {($n): {source: {source: "github", repo: $r}}}' <<<"$markets")"
done
jq --argjson e "$enabled" --argjson k "$markets" '.enabledPlugins = $e | .extraKnownMarketplaces = $k' \
	"$settings" >"$settings.tmp"
mv "$settings.tmp" "$settings"
if [ -n "$RUN_AS" ]; then
	chown "$RUN_AS":"$RUN_AS" "$settings"
fi
