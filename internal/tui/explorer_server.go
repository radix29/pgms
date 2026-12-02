package tui

import (
	"github.com/radix29/pgmo"
)

// explorer_server.go is the cluster-scope half of Object Explorer's loaders:
// the server node's folders, the databases, roles, tablespaces and settings.
// Everything here is read through the connection's own database, since
// pg_database, pg_authid, pg_tablespace and pg_settings are shared catalogs.

// loadServerChildren is the server node's fixed folders.
func loadServerChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return l.folders("", NodeDatabases, NodeRoles, NodeTablespaces, NodeSettings), nil
}

// databasesLoader lists the databases: the template ones (datistemplate) when
// templates is set, the rest otherwise, the Template Databases folder first
// as SSMS lists System Databases. Every database is listed whatever the
// role's privileges, as pg_database is; a database nobody may connect to is
// dimmed, and its expand says why rather than dialling.
func databasesLoader(templates bool) childLoader {
	return func(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
		dbs, err := listChildren(
			func() ([]*pgmo.Database, error) { return l.sc.Server.Databases(l.ctx, pgmo.ObjectFilter{}) },
			func(d *pgmo.Database) *explorerNode {
				if d.IsTemplate != templates {
					return nil
				}
				n := l.node(d.Name, NodeDatabase, "", d.Name, d.Name)
				n.data.Disabled = !d.AllowConnections || d.IsInvalid()
				return n
			})
		if err != nil || templates {
			return dbs, err
		}
		return append([]*explorerNode{l.folder(NodeTemplateDatabases, "")}, dbs...), nil
	}
}

// loadRolesChildren is the Roles folder's two folders.
func loadRolesChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return l.folders("", NodeLoginRoles, NodeGroupRoles), nil
}

// rolesLoader lists the roles of one Roles folder: those that can log in,
// those that cannot (the predefined roles in System Roles first), or the
// predefined roles alone. pgmo's System filter is what tells a predefined
// role; the login split is rolcanlogin, which ObjectFilter has no criterion
// for.
func rolesLoader(folder NodeType) childLoader {
	return func(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
		system := folder == NodeSystemRoles
		roles, err := listChildren(
			func() ([]*pgmo.Role, error) { return l.sc.Server.Roles(l.ctx, pgmo.ObjectFilter{System: &system}) },
			func(r *pgmo.Role) *explorerNode {
				if folder == NodeLoginRoles && !r.CanLogin || folder == NodeGroupRoles && r.CanLogin {
					return nil
				}
				t := NodeGroupRole
				if r.CanLogin {
					t = NodeLoginRole
				}
				return l.node(r.Name, t, "", r.Name, "")
			})
		if err != nil || folder != NodeGroupRoles {
			return roles, err
		}
		return append([]*explorerNode{l.folder(NodeSystemRoles, "")}, roles...), nil
	}
}

func loadTablespacesChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return listChildren(
		func() ([]*pgmo.Tablespace, error) { return l.sc.Server.Tablespaces(l.ctx, pgmo.ObjectFilter{}) },
		func(ts *pgmo.Tablespace) *explorerNode { return l.node(ts.Name, NodeTablespace, "", ts.Name, "") })
}

// loadSettingsChildren lists the parameters the role may see, a changed one
// waiting for a restart marked so: its value in pg_settings is still the old
// one, and nothing else in the row would say.
func loadSettingsChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return listChildren(
		func() ([]*pgmo.Setting, error) { return l.sc.Server.Settings(l.ctx, pgmo.ObjectFilter{}) },
		func(s *pgmo.Setting) *explorerNode {
			label := s.Name
			if s.PendingRestart {
				label += " (pending restart)"
			}
			return l.node(label, NodeSetting, "", s.Name, "")
		})
}
