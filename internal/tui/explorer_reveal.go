package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
)

// explorer_reveal.go takes a Find Object hit to its node in Object Explorer:
// locateObject reads, off the UI goroutine, the nodes the tree lists it under;
// Reveal then walks them, each step a Details drill (drillInto), so loading,
// Group by Schema and a user who moved on meanwhile are the drill's to handle.

// objectPath is where Object Explorer lists an object.
type objectPath struct {
	// steps are the nodes from the database's folder down to the object.
	steps []nodeKey
	// node is the object as its folder's loader reads it, detached from the
	// tree, for the menus' actions. A column's is its relation.
	node *explorerNode
}

// revealFolders is the database folder listing each object type a search
// finds, and its System folder where the family has one.
var revealFolders = map[NodeType]struct{ user, system NodeType }{
	NodeTable:            {NodeTables, NodeSystemTables},
	NodeView:             {NodeViews, NodeSystemViews},
	NodeMaterializedView: {user: NodeMaterializedViews},
	NodeForeignTable:     {user: NodeForeignTables},
	NodeFunction:         {NodeFunctions, NodeSystemFunctions},
	NodeProcedure:        {user: NodeProcedures},
	NodeAggregate:        {NodeAggregates, NodeSystemAggregates},
	NodeSequence:         {user: NodeSequences},
	NodeDataType:         {NodeDataTypes, NodeSystemDataTypes},
	NodeDomain:           {NodeDomains, NodeSystemDomains},
}

// locateObject reads where the tree lists h, an object of database dbName. A
// partition is under its parent's Partitions folder, a trigger and a column
// under their relation's.
func locateObject(l loaderCtx, dbName string, h foundObject) (*objectPath, error) {
	obj := nodeData{Type: h.typ, DBName: dbName, Schema: h.schema, Name: h.name}
	switch {
	case h.column != "":
		p, err := locateRelation(l, obj, h.system)
		if err != nil {
			return nil, err
		}
		p.steps = append(p.steps, partFolder(obj, NodeColumns).key(),
			nodeData{Type: NodeColumn, DBName: dbName, Schema: h.schema, Name: h.column, Table: h.name}.key())
		return p, nil
	case h.typ == NodeTrigger:
		rel, err := triggerRelation(l, dbName, h)
		if err != nil {
			return nil, err
		}
		p, err := locateRelation(l, rel, h.system)
		if err != nil {
			return nil, err
		}
		folder := partFolder(rel, NodeTriggers)
		obj.Table = h.table
		if p.node, err = listedNode(l, folder, obj.key()); err != nil {
			return nil, err
		}
		p.steps = append(p.steps, folder.key(), obj.key())
		return p, nil
	case h.typ == NodeFunction, h.typ == NodeProcedure, h.typ == NodeAggregate:
		args, err := overloadArgs(l, dbName, h)
		if err != nil {
			return nil, err
		}
		obj.Args = args
	}
	return locateRelation(l, obj, h.system)
}

// locateRelation is locateObject for an object of a database folder: a
// partition's path goes through each of its ancestors.
func locateRelation(l loaderCtx, obj nodeData, system bool) (*objectPath, error) {
	chain, err := partitionChain(l, obj)
	if err != nil {
		return nil, err
	}
	folders, ok := revealFolders[obj.Type]
	if len(chain) > 1 {
		folders, ok = revealFolders[NodeTable], true // the root's
	}
	if !ok {
		return nil, fmt.Errorf("no folder of Object Explorer lists a %s", nodeTypeName(obj.Type))
	}
	listing := nodeData{Type: folders.user, DBName: obj.DBName}
	p := new(objectPath)
	p.steps = append(p.steps, listing.key())
	if system && folders.system != NodeServer {
		listing.Type = folders.system
		p.steps = append(p.steps, listing.key())
	}
	for i, d := range chain {
		if i > 0 {
			listing = partFolder(chain[i-1], NodePartitions)
			p.steps = append(p.steps, listing.key())
		}
		p.steps = append(p.steps, d.key())
	}
	p.node, err = listedNode(l, listing, obj.key())
	return p, err
}

// partitionChain is obj, after the partitioned tables above it if it is a
// partition, the root first.
func partitionChain(l loaderCtx, obj nodeData) ([]nodeData, error) {
	chain := []nodeData{obj}
	d := l.database(obj.DBName)
	for {
		var parents []pgmo.ObjectName
		partition := false
		switch top := chain[0]; top.Type {
		case NodeTable:
			t, err := d.TableByName(l.ctx, top.Schema, top.Name)
			if err != nil {
				return nil, err
			}
			parents, partition = t.Parents, t.IsPartition
		case NodeForeignTable:
			t, err := d.ForeignTableByName(l.ctx, top.Schema, top.Name)
			if err != nil {
				return nil, err
			}
			parents, partition = t.Parents, t.IsPartition
		}
		if !partition || len(parents) == 0 {
			return chain, nil
		}
		chain = slices.Insert(chain, 0, nodeData{Type: NodeTable, DBName: obj.DBName,
			Schema: parents[0].Schema, Name: parents[0].Name})
	}
}

// partFolder is rel's folder of type t, as loadRelationChildren makes it.
func partFolder(rel nodeData, t NodeType) nodeData {
	return nodeData{Type: t, DBName: rel.DBName, Schema: rel.Schema, Name: rel.Name, Relation: rel.Type}
}

// listedNode runs folder's loader, narrowed to the name where the listing
// takes a filter, and returns the node for key.
func listedNode(l loaderCtx, folder nodeData, key nodeKey) (*explorerNode, error) {
	folder.conn = l.sc
	if len(filterProps(folder.Type)) > 0 {
		folder.Filter = &nodeFilter{criteria: []filterCriterion{
			{prop: filterProp{id: fpName}, op: opEquals, value: pgsql.QuoteIdent(key.Name)},
			{prop: filterProp{id: fpSchema}, op: opEquals, value: pgsql.QuoteIdent(key.Schema)},
		}}
	}
	nodes, err := childLoaders[folder.Type](l, &explorerNode{data: folder})
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if n.data.key() == key {
			return n, nil
		}
	}
	return nil, fmt.Errorf("%s: %w", pgsql.QualifiedName(key.Schema, key.Name), pgmo.ErrNotFound)
}

// triggerRelation is the relation trigger h is on: a search names it, not its
// kind.
func triggerRelation(l loaderCtx, dbName string, h foundObject) (nodeData, error) {
	found, err := l.database(dbName).Search(l.ctx, routineKey{schema: h.schema, name: h.table}.filter())
	if err != nil {
		return nodeData{}, err
	}
	for _, r := range found {
		switch t := foundTypes[r.Type]; t {
		case NodeTable, NodeView, NodeForeignTable:
			return nodeData{Type: t, DBName: dbName, Schema: r.Schema, Name: r.Name}, nil
		}
	}
	return nodeData{}, fmt.Errorf("%s: %w", pgsql.QualifiedName(h.schema, h.table), pgmo.ErrNotFound)
}

// overloadArgs is nodeData.Args of the routine h, picked by its OID among the
// overloads of its name.
func overloadArgs(l loaderCtx, dbName string, h foundObject) (string, error) {
	d, k := l.database(dbName), routineKey{schema: h.schema, name: h.name}
	var (
		args  []string
		found bool
		err   error
	)
	pick := func(oid pgmo.OID, r pgmo.RoutineIdentity) {
		if oid == h.oid {
			args, found = r.ArgumentTypeNames, true
		}
	}
	switch h.typ {
	case NodeProcedure:
		var all []*pgmo.Procedure
		all, err = d.Procedures(l.ctx, k.filter())
		for _, r := range all {
			pick(r.OID, r.RoutineIdentity)
		}
	case NodeAggregate:
		var all []*pgmo.Aggregate
		all, err = d.Aggregates(l.ctx, k.filter())
		for _, r := range all {
			pick(r.OID, r.RoutineIdentity)
		}
	default:
		var all []*pgmo.Function
		all, err = d.Functions(l.ctx, k.filter())
		for _, r := range all {
			pick(r.OID, r.RoutineIdentity)
		}
	}
	if err == nil && !found {
		err = fmt.Errorf("%s: %w", pgsql.QualifiedName(h.schema, h.name), pgmo.ErrNotFound)
	}
	return strings.Join(args, ", "), err
}

// Reveal selects the node steps lead to under database dbName of sc, loading
// and expanding what is above it. A selection the user makes meanwhile ends
// it, as it does a Details drill.
func (oe *ObjectExplorer) Reveal(sc *db.ServerConn, dbName string, template bool, steps []nodeKey) {
	path := []nodeKey{{Type: NodeDatabases}}
	if template {
		path = append(path, nodeKey{Type: NodeTemplateDatabases})
	}
	path = append(path, nodeKey{Type: NodeDatabase, DBName: dbName, Name: dbName})
	for _, r := range oe.tree.Roots() {
		if r.data.conn == sc {
			oe.revealStep(r, append(path, steps...), false)
			return
		}
	}
	oe.app.setStatus(notConnectedMessage)
}

// revealStep goes from parent to the child steps[0] names, then on. reread is
// set once parent was read again for this step.
func (oe *ObjectExplorer) revealStep(parent *explorerNode, steps []nodeKey, reread bool) {
	reread = reread || !parent.Loaded
	key := steps[0]
	var next func(*explorerNode)
	if len(steps) > 1 {
		next = func(n *explorerNode) { oe.revealStep(n, steps[1:], false) }
	}
	oe.drillInto(parent, func(n *explorerNode) bool { return n.data.key() == key }, next, func() {
		filtered := parent.data.Filter.active()
		if !filtered && !reread {
			// Listed before the object was created, renamed or moved.
			oe.Reload(parent)
			oe.revealStep(parent, steps, true)
			return
		}
		oe.tree.Select(parent)
		oe.app.setStatus(revealMissText(parent, key))
	})
}

// revealMissText is why key is not among parent's children.
func revealMissText(parent *explorerNode, key nodeKey) string {
	name := key.Name
	if key.Schema != "" && key.Table == "" {
		name = key.Schema + "." + name
	}
	if name == "" {
		name = nodeTypeName(key.Type)
	}
	switch {
	case parent.data.Filter.active():
		return fmt.Sprintf("%s is not in the filtered %s (%s): use Remove Filter to show it",
			name, parent.label, parent.data.Filter.summary())
	case len(parent.Children) == 1 && parent.Children[0].data.Type == NodeError:
		return fmt.Sprintf("%s: %s", parent.label, parent.Children[0].label)
	}
	return fmt.Sprintf("%s is no longer in %s", name, parent.label)
}
