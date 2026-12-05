// Package gate answers one question for the application layer: may this
// connection be offered this action?
//
// A [Right] is one thing that permits an action — ownership of the object,
// a grant option on it, the standing to manage or grant a role, a role
// attribute — and [RightsAllow] is the whole of the rule. The Properties
// pages and the menus ask it alike: one copy, never a second (gossms's
// pageReadOnlyReason once kept its own and drifted).
//
// The rule fails *open*: an action is withheld only when the server answered
// "no" to every right that would permit it, so an unprobed connection, a
// failed probe and a role created since the probe all leave the action
// offered, and the server refuses it if it must. A superuser is offered
// everything.
//
// PostgreSQL has no DENY: what a role may do is the sum of what it holds, so
// unlike gossms's gate nothing here withholds against a grant.
//
// The package knows nothing about App and imports only pgmo, internal/db and
// tuikit/controls; it never imports tui. docs/db-rules.md § Permission gating
// is the authority on what a right may be declared for.
package gate
