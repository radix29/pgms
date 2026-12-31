package tui

import (
	"github.com/radix29/pgmo"
)

// explorer_server.go is the cluster-scope half of Object Explorer's loaders:
// the server node's folders, the databases, roles, tablespaces and settings.
// Everything here is read through the connection's own database, since
// pg_database, pg_authid, pg_tablespace and pg_settings are shared catalogs.
// Each listing folder reads with its folder filter (explorer_filter.go).

// loadServerChildren is the server node's fixed folders, then pg_cron's
// where it is installed (explorer_cron.go).
func loadServerChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	out := l.folders("", NodeDatabases, NodeRoles, NodeTablespaces, NodeSettings, NodeReplication)
	if cron := cronFolder(l); cron != nil {
		out = append(out, cron)
	}
	return out, nil
}

// databasesLoader lists the databases: the template ones (datistemplate) when
// templates is set, the rest otherwise, the Template Databases folder first
// as SSMS lists System Databases. Every database is listed whatever the
// role's privileges, as pg_database is; a database nobody may connect to is
// dimmed, and its expand says why rather than dialling.
func databasesLoader(templates bool) childLoader {
	return func(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
		f := node.data.Filter.objectFilter(pgmo.ObjectFilter{})
		dbs, err := listChildren(
			func() ([]*pgmo.Database, error) { return l.sc.Server.Databases(l.ctx, f) },
			func(d *pgmo.Database) *explorerNode {
				if d.IsTemplate != templates {
					return nil
				}
				label := d.Name
				if serviceDatabase(l.sc.Capabilities(), d) {
					label += " (service)"
				}
				n := l.node(label, NodeDatabase, "", d.Name, d.Name)
				n.data.Disabled = !d.AllowConnections || d.IsInvalid()
				n.data.Owner, n.data.Template = d.Owner, d.IsTemplate
				n.detail = databaseDetail(d)
				return n
			})
		if err != nil || templates {
			return dbs, err
		}
		return append([]*explorerNode{l.folder(NodeTemplateDatabases, "")}, dbs...), nil
	}
}

// serviceDatabase reports a managed service's own database (rdsadmin,
// azure_sys, cloudsqladmin), which refuses everyone else, mostly in pg_hba.conf
// where no catalog shows it: one a superuser owns on a server that hands out no
// superuser. Not postgres, there to be connected to whoever owns it.
func serviceDatabase(c *pgmo.Capabilities, d *pgmo.Database) bool {
	if c.Managed() == pgmo.ManagedNone || c.IsSuperuser() || d.IsTemplate || d.Name == "postgres" {
		return false
	}
	super, _ := c.IsSuperuserRole(d.Owner)
	return super
}

// loadRolesChildren is the Roles folder's two folders.
func loadRolesChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return l.folders("", NodeLoginRoles, NodeGroupRoles), nil
}

// rolesLoader lists the roles of one Roles folder: those that can log in,
// those that cannot (the predefined roles in System Roles first), or the
// predefined roles alone. pgmo's System filter is what tells a predefined
// role; the login split is rolcanlogin, which ObjectFilter has no criterion
// for. A managed service's own roles are system roles too: its users cannot
// change them.
func rolesLoader(folder NodeType) childLoader {
	return func(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
		system := folder == NodeSystemRoles
		service := l.sc.Capabilities().Managed()
		criteria := pgmo.ObjectFilter{System: &system}
		if service != pgmo.ManagedNone {
			criteria.System = nil // told apart below, by name too
		}
		f := node.data.Filter.objectFilter(criteria)
		roles, err := listChildren(
			func() ([]*pgmo.Role, error) { return l.sc.Server.Roles(l.ctx, f) },
			func(r *pgmo.Role) *explorerNode {
				if service != pgmo.ManagedNone && system != (r.IsPredefined() || service.OwnsRole(r.Name)) {
					return nil
				}
				if folder == NodeLoginRoles && !r.CanLogin || folder == NodeGroupRoles && r.CanLogin {
					return nil
				}
				t := NodeGroupRole
				if r.CanLogin {
					t = NodeLoginRole
				}
				n := l.node(r.Name, t, "", r.Name, "")
				n.data.System, n.data.Superuser, n.data.Replication = system, r.Superuser, r.Replication
				n.detail = roleDetail(r)
				return n
			})
		if err != nil || folder != NodeGroupRoles {
			return roles, err
		}
		return append([]*explorerNode{l.folder(NodeSystemRoles, "")}, roles...), nil
	}
}

func loadTablespacesChildren(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
	f := node.data.Filter.objectFilter(pgmo.ObjectFilter{})
	return listChildren(
		func() ([]*pgmo.Tablespace, error) { return l.sc.Server.Tablespaces(l.ctx, f) },
		func(ts *pgmo.Tablespace) *explorerNode {
			n := l.node(ts.Name, NodeTablespace, "", ts.Name, "")
			owned(n, ts.Owner, ts.IsSystem).detail = tablespaceDetail(ts)
			return n
		})
}

// loadSettingsChildren lists the parameters the role may see, a changed one
// waiting for a restart marked so: its value in pg_settings is still the old
// one, and nothing else in the row would say.
func loadSettingsChildren(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
	f := node.data.Filter.objectFilter(pgmo.ObjectFilter{})
	return listChildren(
		func() ([]*pgmo.Setting, error) { return l.sc.Server.Settings(l.ctx, f) },
		func(s *pgmo.Setting) *explorerNode {
			label := s.Name
			if s.PendingRestart {
				label += " (pending restart)"
			}
			n := l.node(label, NodeSetting, "", s.Name, "")
			n.detail = settingDetail(s)
			return n
		})
}
