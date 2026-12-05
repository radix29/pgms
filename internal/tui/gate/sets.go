package gate

import "github.com/radix29/pgmo"

// sets.go is the named right sets an action asks about, one function per
// action family so a set is never written twice and cannot drift. Each was
// checked live on pg15 and pg18.

// OwnerRights are what permits ALTER and COMMENT ON an object with an owner:
// a schema, sequence, table, index (its table's owner), view, routine,
// database, tablespace, extension. The owner's privileges alone; a superuser
// besides, as always.
func OwnerRights() []Right { return []Right{Ownership} }

// PrivilegeRights are what permits GRANT and REVOKE on an object: its owner's
// privileges, or a grant option held on it (which permits granting that
// privilege only; the server refuses the rest).
func PrivilegeRights() []Right { return []Right{Ownership, GrantOption} }

// RoleGeneralRights are what permits a write on a role's General page: ALTER
// ROLE … WITH, or, on one's own role, a new password (the one ALTER ROLE a
// role may make of itself without CREATEROLE) — so it is also what permits
// the Password rows. RoleAttributeRights narrows it per attribute.
func RoleGeneralRights() []Right { return []Right{RoleAlter, Self} }

// RoleParameterRights are what permits ALTER ROLE … [IN DATABASE …] SET: a
// role manages its own defaults (only those the server lets a user set).
func RoleParameterRights() []Right { return []Right{RoleManage, Self} }

// RoleCommentRights are what permits COMMENT ON ROLE — not Self: a role may
// not comment on itself without CREATEROLE (and from 16 ADMIN OPTION on
// itself).
func RoleCommentRights() []Right { return []Right{RoleManage} }

// RoleGrantRights are what permits GRANT and REVOKE of a role, aimed at the
// role being granted.
func RoleGrantRights() []Right { return []Right{RoleGrantor} }

// RoleAttributeRights are the groups ALTER ROLE … WITH attr needs, every
// group passing (AllowsAll): attr as the server spells it (SUPERUSER,
// CREATEDB, …).
//
//   - SUPERUSER: a superuser.
//   - REPLICATION and BYPASSRLS: before 16 a superuser; from 16 RoleAlter
//     and the attribute held oneself.
//   - CREATEDB: RoleAlter, and from 16 CREATEDB held oneself.
//   - Every other (LOGIN, CREATEROLE, INHERIT, CONNECTION LIMIT, VALID
//     UNTIL): RoleAlter.
func RoleAttributeRights(attr string, v pgmo.ServerVersion) [][]Right {
	v16 := v >= pgmo.PostgreSQL16
	alter := []Right{RoleAlter}
	switch attr {
	case "SUPERUSER":
		return [][]Right{{Superuser}}
	case "REPLICATION":
		if !v16 {
			return [][]Right{{Superuser}}
		}
		return [][]Right{alter, {Replication}}
	case "BYPASSRLS":
		if !v16 {
			return [][]Right{{Superuser}}
		}
		return [][]Right{alter, {BypassRLS}}
	case "CREATEDB":
		if v16 {
			return [][]Right{alter, {CreateDB}}
		}
	}
	return [][]Right{alter}
}

// LeakproofRights are what permits marking a function LEAKPROOF; NOT
// LEAKPROOF is the owner's.
func LeakproofRights() []Right { return []Right{Superuser} }
