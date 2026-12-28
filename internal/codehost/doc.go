// Package codehost reads a code host's pull requests for the PR watcher
// (the architecture book's pr-watcher.md): GitHub's pull requests, their
// reviews, and their head commit's check runs and statuses (GitHub), and
// GitLab's merge requests, their approvals, and their pipelines (GitLab).
// Gate is a connection's rate-limit gate, shared by every caller on the
// connection.
package codehost
