# Architecture decisions

These decisions apply to the first release. See [upstream evidence](architecture.md) and [security boundaries](security.md) before revisiting them.

## 001 · Run one AutoKuma process per input generation

AutoKuma enumerates files before reopening them. Replacing individual files or switching a symlink mid-scan can mix generations. The supervisor prepares a complete private directory and reaps the previous process before starting its successor. This costs a restart on changes. Unchanged publications refresh freshness without a new generation. Reader evidence ends at process startup.

## 002 · Preserve withdrawn monitors

A deletion can destroy history, and missing input can indicate a temporary failure. The dedicated reader enforces keep. The receiver tracks pending IDs and degrades readiness until a human pauses the correct check in Kuma and acknowledges it. Revoking a publisher token stops future publication. It cannot stop traffic from a running check.

## 003 · Require explicit initialization

A new empty disk and an unavailable state mount can look identical. Only an operator may initialize storage. The marker records expected client files. Existing state, lock and directory checks guard ordinary startup and publication. Restore a complete backup if storage is lost.

## 004 · Keep administration local

The receiver's private Unix socket uses filesystem access for operator authorization. It has a separate HTTP handler. Public HTTPS only grants control over the authenticated client's own snapshot. A reader heartbeat can inform operators without giving the reader an administration token.
