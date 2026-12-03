package tui

// tree_node_kinds.go is what each NodeType intrinsically is: folder or
// object, whether it has children, its display name and its glyphs. One row
// per type, indexed by the type itself, so a new NodeType is a missing row
// that TestEveryNodeTypeHasAKind names — not a default case (gossms's
// tree_node_kinds.go). What a type *does* (loaders, menus) stays in its
// feature file.

// nodeClass is a node type's place in the tree. The zero value is no class,
// so a row left out of nodeKinds reads as missing rather than as a leaf.
type nodeClass uint8

const (
	// kindLeaf is an object with no children.
	kindLeaf nodeClass = iota + 1
	// kindExpandable is an object that has children (the server, a database).
	kindExpandable
	// kindFolder is a grouping node ("Tables", "Views"): the folder glyph,
	// and always children.
	kindFolder
	// kindPlaceholder is NodeLoading and NodeError: not objects, no children.
	kindPlaceholder
)

// nodeKind is one NodeType's row. name is the noun: singular for an object,
// the folder's tree label for a folder. emoji and symbol are the object
// glyphs of the Emoji and Symbols styles (Portable derives from Symbols, see
// objectIconPortable); a folder has none, as nodeIcon draws every folder
// with folderIcon.
type nodeKind struct {
	class  nodeClass
	name   string
	emoji  rune
	symbol rune
}

// kindOf returns t's row, or the zero row for a value outside the enum.
func kindOf(t NodeType) nodeKind {
	if t < 0 || t >= nodeTypeCount {
		return nodeKind{}
	}
	return nodeKinds[t]
}

// isContainerNode reports whether t is a grouping ("folder") node such as
// "Tables", rather than a concrete PostgreSQL object.
func isContainerNode(t NodeType) bool { return kindOf(t).class == kindFolder }

// hasChildren reports whether this node type can ever have children.
func hasChildren(t NodeType) bool {
	c := kindOf(t).class
	return c == kindFolder || c == kindExpandable
}

// groupedFolderTypes are the folders Group by Schema regroups into one
// NodeSchemaGroup per schema: every family whose objects are schema-scoped
// and listed as schema.name, and its System folder. Schemas (the schemas
// themselves), Extensions, Event Triggers, Foreign Data Wrappers and a
// relation's folders stay flat.
var groupedFolderTypes = map[NodeType]bool{
	NodeTables:            true,
	NodeSystemTables:      true,
	NodeViews:             true,
	NodeSystemViews:       true,
	NodeMaterializedViews: true,
	NodeForeignTables:     true,
	NodeFunctions:         true,
	NodeSystemFunctions:   true,
	NodeProcedures:        true,
	NodeAggregates:        true,
	NodeSystemAggregates:  true,
	NodeSequences:         true,
	NodeDataTypes:         true,
	NodeSystemDataTypes:   true,
	NodeDomains:           true,
	NodeSystemDomains:     true,
}

// nodeTypeName returns the node type's display name.
func nodeTypeName(t NodeType) string { return kindOf(t).name }

// Tables, views, materialized views and foreign tables are expandable: their
// folders are relationFolders (explorer_relations.go).
var nodeKinds = [nodeTypeCount]nodeKind{
	NodeServer:              {kindExpandable, "Server", '🖥', '▤'},
	NodeDatabases:           {kindFolder, "Databases", 0, 0},
	NodeTemplateDatabases:   {kindFolder, "Template Databases", 0, 0},
	NodeDatabase:            {kindExpandable, "Database", '🛢', '⛁'},
	NodeSchemas:             {kindFolder, "Schemas", 0, 0},
	NodeSystemSchemas:       {kindFolder, "System Schemas", 0, 0},
	NodeSchema:              {kindLeaf, "Schema", '🧩', '▧'},
	NodeTables:              {kindFolder, "Tables", 0, 0},
	NodeSystemTables:        {kindFolder, "System Tables", 0, 0},
	NodeTable:               {kindExpandable, "Table", '▤', '▦'},
	NodeViews:               {kindFolder, "Views", 0, 0},
	NodeSystemViews:         {kindFolder, "System Views", 0, 0},
	NodeView:                {kindExpandable, "View", '🪟', '◫'},
	NodeMaterializedViews:   {kindFolder, "Materialized Views", 0, 0},
	NodeMaterializedView:    {kindExpandable, "Materialized View", '🧊', '◩'},
	NodeForeignTables:       {kindFolder, "Foreign Tables", 0, 0},
	NodeForeignTable:        {kindExpandable, "Foreign Table", '🌐', '⊙'},
	NodeFunctions:           {kindFolder, "Functions", 0, 0},
	NodeSystemFunctions:     {kindFolder, "System Functions", 0, 0},
	NodeFunction:            {kindLeaf, "Function", 'ƒ', 'ƒ'},
	NodeProcedures:          {kindFolder, "Procedures", 0, 0},
	NodeProcedure:           {kindLeaf, "Procedure", '⚙', '⚙'},
	NodeAggregates:          {kindFolder, "Aggregates", 0, 0},
	NodeSystemAggregates:    {kindFolder, "System Aggregates", 0, 0},
	NodeAggregate:           {kindLeaf, "Aggregate", '∑', '∑'},
	NodeSequences:           {kindFolder, "Sequences", 0, 0},
	NodeSequence:            {kindLeaf, "Sequence", '🔢', '↑'},
	NodeDataTypes:           {kindFolder, "Types", 0, 0},
	NodeSystemDataTypes:     {kindFolder, "System Types", 0, 0},
	NodeDataType:            {kindLeaf, "Type", '🧬', '◪'},
	NodeDomains:             {kindFolder, "Domains", 0, 0},
	NodeSystemDomains:       {kindFolder, "System Domains", 0, 0},
	NodeDomain:              {kindLeaf, "Domain", '🔡', '◨'},
	NodeExtensions:          {kindFolder, "Extensions", 0, 0},
	NodeExtension:           {kindLeaf, "Extension", '📦', '⊛'},
	NodeEventTriggers:       {kindFolder, "Event Triggers", 0, 0},
	NodeEventTrigger:        {kindLeaf, "Event Trigger", '⚡', '⚡'},
	NodeForeignDataWrappers: {kindFolder, "Foreign Data Wrappers", 0, 0},
	NodeForeignDataWrapper:  {kindLeaf, "Foreign Data Wrapper", '🔌', '⊸'},
	NodeRoles:               {kindFolder, "Roles", 0, 0},
	NodeLoginRoles:          {kindFolder, "Login Roles", 0, 0},
	NodeGroupRoles:          {kindFolder, "Group Roles", 0, 0},
	NodeSystemRoles:         {kindFolder, "System Roles", 0, 0},
	NodeLoginRole:           {kindLeaf, "Login Role", '👤', '♙'},
	NodeGroupRole:           {kindLeaf, "Group Role", '🎭', '♟'},
	NodeTablespaces:         {kindFolder, "Tablespaces", 0, 0},
	NodeTablespace:          {kindLeaf, "Tablespace", '🗄', '▩'},
	NodeSettings:            {kindFolder, "Settings", 0, 0},
	NodeSetting:             {kindLeaf, "Setting", '🎚', '≔'},
	NodeColumns:             {kindFolder, "Columns", 0, 0},
	NodeColumn:              {kindLeaf, "Column", '🏷', '⁞'},
	NodeConstraints:         {kindFolder, "Constraints", 0, 0},
	NodeConstraint:          {kindLeaf, "Constraint", '🗝', '⚿'},
	NodeIndexes:             {kindFolder, "Indexes", 0, 0},
	NodeIndex:               {kindLeaf, "Index", '📇', '⌗'},
	NodeTriggers:            {kindFolder, "Triggers", 0, 0},
	NodeTrigger:             {kindLeaf, "Trigger", '⚡', '⚡'},
	NodePolicies:            {kindFolder, "Policies", 0, 0},
	NodePolicy:              {kindLeaf, "Policy", '🛡', '◈'},
	NodePartitions:          {kindFolder, "Partitions", 0, 0},
	NodeRules:               {kindFolder, "Rules", 0, 0},
	NodeRule:                {kindLeaf, "Rule", '📜', '§'},
	NodeStatistics:          {kindFolder, "Statistics", 0, 0},
	NodeStatistic:           {kindLeaf, "Statistic", '📊', '▥'},
	NodeSchemaGroup:         {kindFolder, "Schema Group", 0, 0},
	NodeLoading:             {kindPlaceholder, "Loading", '⏳', '…'},
	NodeError:               {kindPlaceholder, "Error", '⚠', '✗'},
}
