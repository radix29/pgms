package sqledit

// sqlKeywords is every word the highlighter colours as a keyword, upper-cased:
// PostgreSQL's keywords and its built-in type names. init adds
// sqlSystemFunctions, its aggregate and window functions, which colour as
// keywords unless the palette gives EditorSystemFunction a colour of its own.
// Each group is what the server reports, not a list from memory,
// taken from pg15, pg18 and pg19 and merged so a word any of them knows is
// coloured (RECHECK is 15's only; ABSENT, JSON_TABLE, MERGE_ACTION and the
// rest of 16-18's SQL/JSON words are newer; REPACK, WAIT, LSN, IGNORE and
// RESPECT are 19's). A word in an earlier group is not repeated in a later one.
var sqlKeywords = map[string]bool{
	// Keywords of every category — reserved, unreserved, column-name and
	// type/function-name — as unreserved ones (INSERT, UPDATE, BEGIN, NAME)
	// are statement verbs and clause words too:
	//
	//	SELECT upper(word) FROM pg_get_keywords()
	"ABORT": true, "ABSENT": true, "ABSOLUTE": true, "ACCESS": true,
	"ACTION": true, "ADD": true, "ADMIN": true, "AFTER": true, "AGGREGATE": true,
	"ALL": true, "ALSO": true, "ALTER": true, "ALWAYS": true, "ANALYSE": true,
	"ANALYZE": true, "AND": true, "ANY": true, "ARRAY": true, "AS": true,
	"ASC": true, "ASENSITIVE": true, "ASSERTION": true, "ASSIGNMENT": true,
	"ASYMMETRIC": true, "AT": true, "ATOMIC": true, "ATTACH": true,
	"ATTRIBUTE": true, "AUTHORIZATION": true, "BACKWARD": true, "BEFORE": true,
	"BEGIN": true, "BETWEEN": true, "BIGINT": true, "BINARY": true, "BIT": true,
	"BOOLEAN": true, "BOTH": true, "BREADTH": true, "BY": true, "CACHE": true,
	"CALL": true, "CALLED": true, "CASCADE": true, "CASCADED": true, "CASE": true,
	"CAST": true, "CATALOG": true, "CHAIN": true, "CHAR": true, "CHARACTER": true,
	"CHARACTERISTICS": true, "CHECK": true, "CHECKPOINT": true, "CLASS": true,
	"CLOSE": true, "CLUSTER": true, "COALESCE": true, "COLLATE": true,
	"COLLATION": true, "COLUMN": true, "COLUMNS": true, "COMMENT": true,
	"COMMENTS": true, "COMMIT": true, "COMMITTED": true, "COMPRESSION": true,
	"CONCURRENTLY": true, "CONDITIONAL": true, "CONFIGURATION": true,
	"CONFLICT": true, "CONNECTION": true, "CONSTRAINT": true, "CONSTRAINTS": true,
	"CONTENT": true, "CONTINUE": true, "CONVERSION": true, "COPY": true,
	"COST": true, "CREATE": true, "CROSS": true, "CSV": true, "CUBE": true,
	"CURRENT": true, "CURRENT_CATALOG": true, "CURRENT_DATE": true,
	"CURRENT_ROLE": true, "CURRENT_SCHEMA": true, "CURRENT_TIME": true,
	"CURRENT_TIMESTAMP": true, "CURRENT_USER": true, "CURSOR": true,
	"CYCLE": true, "DATA": true, "DATABASE": true, "DAY": true,
	"DEALLOCATE": true, "DEC": true, "DECIMAL": true, "DECLARE": true,
	"DEFAULT": true, "DEFAULTS": true, "DEFERRABLE": true, "DEFERRED": true,
	"DEFINER": true, "DELETE": true, "DELIMITER": true, "DELIMITERS": true,
	"DEPENDS": true, "DEPTH": true, "DESC": true, "DETACH": true,
	"DICTIONARY": true, "DISABLE": true, "DISCARD": true, "DISTINCT": true,
	"DO": true, "DOCUMENT": true, "DOMAIN": true, "DOUBLE": true, "DROP": true,
	"EACH": true, "ELSE": true, "EMPTY": true, "ENABLE": true, "ENCODING": true,
	"ENCRYPTED": true, "END": true, "ENFORCED": true, "ENUM": true, "ERROR": true,
	"ESCAPE": true, "EVENT": true, "EXCEPT": true, "EXCLUDE": true,
	"EXCLUDING": true, "EXCLUSIVE": true, "EXECUTE": true, "EXISTS": true,
	"EXPLAIN": true, "EXPRESSION": true, "EXTENSION": true, "EXTERNAL": true,
	"EXTRACT": true, "FALSE": true, "FAMILY": true, "FETCH": true, "FILTER": true,
	"FINALIZE": true, "FIRST": true, "FLOAT": true, "FOLLOWING": true,
	"FOR": true, "FORCE": true, "FOREIGN": true, "FORMAT": true, "FORWARD": true,
	"FREEZE": true, "FROM": true, "FULL": true, "FUNCTION": true,
	"FUNCTIONS": true, "GENERATED": true, "GLOBAL": true, "GRANT": true,
	"GRANTED": true, "GREATEST": true, "GROUP": true, "GROUPING": true,
	"GROUPS": true, "HANDLER": true, "HAVING": true, "HEADER": true, "HOLD": true,
	"HOUR": true, "IDENTITY": true, "IF": true, "IGNORE": true, "ILIKE": true, "IMMEDIATE": true,
	"IMMUTABLE": true, "IMPLICIT": true, "IMPORT": true, "IN": true,
	"INCLUDE": true, "INCLUDING": true, "INCREMENT": true, "INDENT": true,
	"INDEX": true, "INDEXES": true, "INHERIT": true, "INHERITS": true,
	"INITIALLY": true, "INLINE": true, "INNER": true, "INOUT": true,
	"INPUT": true, "INSENSITIVE": true, "INSERT": true, "INSTEAD": true,
	"INT": true, "INTEGER": true, "INTERSECT": true, "INTERVAL": true,
	"INTO": true, "INVOKER": true, "IS": true, "ISNULL": true, "ISOLATION": true,
	"JOIN": true, "JSON": true, "JSON_ARRAY": true, "JSON_ARRAYAGG": true,
	"JSON_EXISTS": true, "JSON_OBJECT": true, "JSON_OBJECTAGG": true,
	"JSON_QUERY": true, "JSON_SCALAR": true, "JSON_SERIALIZE": true,
	"JSON_TABLE": true, "JSON_VALUE": true, "KEEP": true, "KEY": true,
	"KEYS": true, "LABEL": true, "LANGUAGE": true, "LARGE": true, "LAST": true,
	"LATERAL": true, "LEADING": true, "LEAKPROOF": true, "LEAST": true,
	"LEFT": true, "LEVEL": true, "LIKE": true, "LIMIT": true, "LISTEN": true,
	"LOAD": true, "LOCAL": true, "LOCALTIME": true, "LOCALTIMESTAMP": true,
	"LOCATION": true, "LOCK": true, "LOCKED": true, "LOGGED": true, "LSN": true,
	"MAPPING": true, "MATCH": true, "MATCHED": true, "MATERIALIZED": true,
	"MAXVALUE": true, "MERGE": true, "MERGE_ACTION": true, "METHOD": true,
	"MINUTE": true, "MINVALUE": true, "MODE": true, "MONTH": true, "MOVE": true,
	"NAME": true, "NAMES": true, "NATIONAL": true, "NATURAL": true, "NCHAR": true,
	"NESTED": true, "NEW": true, "NEXT": true, "NFC": true, "NFD": true,
	"NFKC": true, "NFKD": true, "NO": true, "NONE": true, "NORMALIZE": true,
	"NORMALIZED": true, "NOT": true, "NOTHING": true, "NOTIFY": true,
	"NOTNULL": true, "NOWAIT": true, "NULL": true, "NULLIF": true, "NULLS": true,
	"NUMERIC": true, "OBJECT": true, "OBJECTS": true, "OF": true, "OFF": true,
	"OFFSET": true, "OIDS": true, "OLD": true, "OMIT": true, "ON": true,
	"ONLY": true, "OPERATOR": true, "OPTION": true, "OPTIONS": true, "OR": true,
	"ORDER": true, "ORDINALITY": true, "OTHERS": true, "OUT": true, "OUTER": true,
	"OVER": true, "OVERLAPS": true, "OVERLAY": true, "OVERRIDING": true,
	"OWNED": true, "OWNER": true, "PARALLEL": true, "PARAMETER": true,
	"PARSER": true, "PARTIAL": true, "PARTITION": true, "PASSING": true,
	"PASSWORD": true, "PATH": true, "PERIOD": true, "PLACING": true, "PLAN": true,
	"PLANS": true, "POLICY": true, "POSITION": true, "PRECEDING": true,
	"PRECISION": true, "PREPARE": true, "PREPARED": true, "PRESERVE": true,
	"PRIMARY": true, "PRIOR": true, "PRIVILEGES": true, "PROCEDURAL": true,
	"PROCEDURE": true, "PROCEDURES": true, "PROGRAM": true, "PUBLICATION": true,
	"QUOTE": true, "QUOTES": true, "RANGE": true, "READ": true, "REAL": true,
	"REASSIGN": true, "RECHECK": true, "RECURSIVE": true, "REF": true,
	"REFERENCES": true, "REFERENCING": true, "REFRESH": true, "REINDEX": true,
	"RELATIVE": true, "RELEASE": true, "RENAME": true, "REPACK": true, "REPEATABLE": true,
	"REPLACE": true, "REPLICA": true, "RESET": true, "RESPECT": true, "RESTART": true,
	"RESTRICT": true, "RETURN": true, "RETURNING": true, "RETURNS": true,
	"REVOKE": true, "RIGHT": true, "ROLE": true, "ROLLBACK": true, "ROLLUP": true,
	"ROUTINE": true, "ROUTINES": true, "ROW": true, "ROWS": true, "RULE": true,
	"SAVEPOINT": true, "SCALAR": true, "SCHEMA": true, "SCHEMAS": true,
	"SCROLL": true, "SEARCH": true, "SECOND": true, "SECURITY": true,
	"SELECT": true, "SEQUENCE": true, "SEQUENCES": true, "SERIALIZABLE": true,
	"SERVER": true, "SESSION": true, "SESSION_USER": true, "SET": true,
	"SETOF": true, "SETS": true, "SHARE": true, "SHOW": true, "SIMILAR": true,
	"SIMPLE": true, "SKIP": true, "SMALLINT": true, "SNAPSHOT": true,
	"SOME": true, "SOURCE": true, "SQL": true, "STABLE": true, "STANDALONE": true,
	"START": true, "STATEMENT": true, "STATISTICS": true, "STDIN": true,
	"STDOUT": true, "STORAGE": true, "STORED": true, "STRICT": true,
	"STRING": true, "STRIP": true, "SUBSCRIPTION": true, "SUBSTRING": true,
	"SUPPORT": true, "SYMMETRIC": true, "SYSID": true, "SYSTEM": true,
	"SYSTEM_USER": true, "TABLE": true, "TABLES": true, "TABLESAMPLE": true,
	"TABLESPACE": true, "TARGET": true, "TEMP": true, "TEMPLATE": true,
	"TEMPORARY": true, "TEXT": true, "THEN": true, "TIES": true, "TIME": true,
	"TIMESTAMP": true, "TO": true, "TRAILING": true, "TRANSACTION": true,
	"TRANSFORM": true, "TREAT": true, "TRIGGER": true, "TRIM": true, "TRUE": true,
	"TRUNCATE": true, "TRUSTED": true, "TYPE": true, "TYPES": true,
	"UESCAPE": true, "UNBOUNDED": true, "UNCOMMITTED": true,
	"UNCONDITIONAL": true, "UNENCRYPTED": true, "UNION": true, "UNIQUE": true,
	"UNKNOWN": true, "UNLISTEN": true, "UNLOGGED": true, "UNTIL": true,
	"UPDATE": true, "USER": true, "USING": true, "VACUUM": true, "VALID": true,
	"VALIDATE": true, "VALIDATOR": true, "VALUE": true, "VALUES": true,
	"VARCHAR": true, "VARIADIC": true, "VARYING": true, "VERBOSE": true,
	"VERSION": true, "VIEW": true, "VIEWS": true, "VIRTUAL": true,
	"VOLATILE": true, "WAIT": true, "WHEN": true, "WHERE": true, "WHITESPACE": true,
	"WINDOW": true, "WITH": true, "WITHIN": true, "WITHOUT": true, "WORK": true,
	"WRAPPER": true, "WRITE": true, "XML": true, "XMLATTRIBUTES": true,
	"XMLCONCAT": true, "XMLELEMENT": true, "XMLEXISTS": true, "XMLFOREST": true,
	"XMLNAMESPACES": true, "XMLPARSE": true, "XMLPI": true, "XMLROOT": true,
	"XMLSERIALIZE": true, "XMLTABLE": true, "YEAR": true, "YES": true,
	"ZONE": true,

	// Built-in type names not already keywords: base, range and multirange
	// types outside the array, pseudo and internal categories, then the pseudo
	// types a CREATE FUNCTION names (VOID, RECORD, ANYELEMENT):
	//
	//	SELECT upper(typname) FROM pg_catalog.pg_type
	//	WHERE typnamespace = 'pg_catalog'::regnamespace AND typname !~ '^(_|pg_)'
	//	  AND ((typtype IN ('b','r','m') AND typcategory::text NOT IN ('A','P','X','Z'))
	//	       OR typtype = 'p')
	//
	// and the serial shorthands CREATE TABLE expands, which are no pg_type rows.
	"ACLITEM": true, "ANYARRAY": true, "ANYCOMPATIBLE": true,
	"ANYCOMPATIBLEARRAY": true, "ANYCOMPATIBLEMULTIRANGE": true,
	"ANYCOMPATIBLENONARRAY": true, "ANYCOMPATIBLERANGE": true, "ANYELEMENT": true,
	"ANYENUM": true, "ANYMULTIRANGE": true, "ANYNONARRAY": true, "ANYRANGE": true,
	"BIGSERIAL": true, "BOOL": true, "BOX": true, "BPCHAR": true, "BYTEA": true,
	"CID": true, "CIDR": true, "CIRCLE": true, "CSTRING": true, "DATE": true,
	"DATEMULTIRANGE": true, "DATERANGE": true, "EVENT_TRIGGER": true,
	"FDW_HANDLER": true, "FLOAT4": true, "FLOAT8": true, "GTSVECTOR": true,
	"INDEX_AM_HANDLER": true, "INET": true, "INT2": true, "INT4": true,
	"INT4MULTIRANGE": true, "INT4RANGE": true, "INT8": true,
	"INT8MULTIRANGE": true, "INT8RANGE": true, "INTERNAL": true, "JSONB": true,
	"JSONPATH": true, "LANGUAGE_HANDLER": true, "LINE": true, "LSEG": true,
	"MACADDR": true, "MACADDR8": true, "MONEY": true, "NUMMULTIRANGE": true,
	"NUMRANGE": true, "OID": true, "OID8": true, "POINT": true, "POLYGON": true, "RECORD": true,
	"REFCURSOR": true, "REGCLASS": true, "REGCOLLATION": true, "REGCONFIG": true, "REGDATABASE": true,
	"REGDICTIONARY": true, "REGNAMESPACE": true, "REGOPER": true,
	"REGOPERATOR": true, "REGPROC": true, "REGPROCEDURE": true, "REGROLE": true,
	"REGTYPE": true, "SERIAL": true, "SERIAL2": true, "SERIAL4": true,
	"SERIAL8": true, "SMALLSERIAL": true, "TABLE_AM_HANDLER": true, "TID": true,
	"TIMESTAMPTZ": true, "TIMETZ": true, "TSMULTIRANGE": true,
	"TSM_HANDLER": true, "TSQUERY": true, "TSRANGE": true, "TSTZMULTIRANGE": true,
	"TSTZRANGE": true, "TSVECTOR": true, "TXID_SNAPSHOT": true, "UUID": true,
	"VARBIT": true, "VOID": true, "XID": true, "XID8": true,
}

// sqlSystemFunctions are the aggregate and window functions not already
// keywords:
//
//	SELECT DISTINCT upper(proname) FROM pg_catalog.pg_proc
//	WHERE pronamespace = 'pg_catalog'::regnamespace AND prokind IN ('a','w')
var sqlSystemFunctions = map[string]bool{
	"ANY_VALUE": true, "ARRAY_AGG": true, "AVG": true, "BIT_AND": true,
	"BIT_OR": true, "BIT_XOR": true, "BOOL_AND": true, "BOOL_OR": true,
	"CORR": true, "COUNT": true, "COVAR_POP": true, "COVAR_SAMP": true,
	"CUME_DIST": true, "DENSE_RANK": true, "EVERY": true, "FIRST_VALUE": true,
	"JSONB_AGG": true, "JSONB_AGG_STRICT": true, "JSONB_OBJECT_AGG": true,
	"JSONB_OBJECT_AGG_STRICT": true, "JSONB_OBJECT_AGG_UNIQUE": true,
	"JSONB_OBJECT_AGG_UNIQUE_STRICT": true, "JSON_AGG": true,
	"JSON_AGG_STRICT": true, "JSON_OBJECT_AGG": true,
	"JSON_OBJECT_AGG_STRICT": true, "JSON_OBJECT_AGG_UNIQUE": true,
	"JSON_OBJECT_AGG_UNIQUE_STRICT": true, "LAG": true, "LAST_VALUE": true,
	"LEAD": true, "MAX": true, "MIN": true, "NTH_VALUE": true, "NTILE": true,
	"PERCENTILE_CONT": true, "PERCENTILE_DISC": true, "PERCENT_RANK": true,
	"RANGE_AGG": true, "RANGE_INTERSECT_AGG": true, "RANK": true,
	"REGR_AVGX": true, "REGR_AVGY": true, "REGR_COUNT": true,
	"REGR_INTERCEPT": true, "REGR_R2": true, "REGR_SLOPE": true, "REGR_SXX": true,
	"REGR_SXY": true, "REGR_SYY": true, "ROW_NUMBER": true, "STDDEV": true,
	"STDDEV_POP": true, "STDDEV_SAMP": true, "STRING_AGG": true, "SUM": true,
	"VARIANCE": true, "VAR_POP": true, "VAR_SAMP": true, "XMLAGG": true,
}

func init() {
	for w := range sqlSystemFunctions {
		sqlKeywords[w] = true
	}
}

// sqlOperatorWords are the keywords SSMS colours as operators rather than as
// keywords, logical operators and join qualifiers, with PostgreSQL's own
// (ILIKE, SIMILAR, ISNULL, NOTNULL, OVERLAPS, NATURAL). Each is also in
// sqlKeywords, which colours them under palettes without
// EditorOperatorWordsAsOperators.
var sqlOperatorWords = map[string]bool{
	"ALL": true, "AND": true, "ANY": true, "BETWEEN": true, "CROSS": true,
	"EXISTS": true, "FULL": true, "ILIKE": true, "IN": true, "INNER": true,
	"IS": true, "ISNULL": true, "JOIN": true, "LEFT": true, "LIKE": true,
	"NATURAL": true, "NOT": true, "NOTNULL": true, "NULL": true, "OR": true,
	"OUTER": true, "OVERLAPS": true, "RIGHT": true, "SIMILAR": true, "SOME": true,
}

// systemSchemas are the schemas whose objects colour as system objects:
// pg_catalog.pg_class, information_schema.tables.
var systemSchemas = map[string]bool{"PG_CATALOG": true, "INFORMATION_SCHEMA": true}

// plpgsqlKeywords are PL/pgSQL's keywords, reserved and unreserved, not
// already in sqlKeywords. They colour only in a PL/pgSQL body: LOOP, QUERY and
// MESSAGE are ordinary names to SQL. No catalog lists them; they are the
// keyword strings in the server's own plpgsql.so, 15 to 18 merged
// (PG_ROUTINE_OID is 16's).
var plpgsqlKeywords = map[string]bool{
	"ALIAS": true, "ASSERT": true, "COLUMN_NAME": true, "CONSTANT": true,
	"CONSTRAINT_NAME": true, "DATATYPE": true, "DEBUG": true, "DETAIL": true,
	"DIAGNOSTICS": true, "DUMP": true, "ELSEIF": true, "ELSIF": true,
	"ERRCODE": true, "EXCEPTION": true, "EXIT": true, "FOREACH": true,
	"GET": true, "HINT": true, "INFO": true, "LOG": true, "LOOP": true,
	"MESSAGE": true, "MESSAGE_TEXT": true, "NOTICE": true, "OPEN": true,
	"PERFORM": true, "PG_CONTEXT": true, "PG_DATATYPE_NAME": true,
	"PG_EXCEPTION_CONTEXT": true, "PG_EXCEPTION_DETAIL": true,
	"PG_EXCEPTION_HINT": true, "PG_ROUTINE_OID": true,
	"PRINT_STRICT_PARAMS": true, "QUERY": true, "RAISE": true,
	"RETURNED_SQLSTATE": true, "REVERSE": true, "ROWTYPE": true,
	"ROW_COUNT": true, "SCHEMA_NAME": true, "SLICE": true, "SQLSTATE": true,
	"STACKED": true, "TABLE_NAME": true, "USE_COLUMN": true,
	"USE_VARIABLE": true, "VARIABLE_CONFLICT": true, "WARNING": true,
	"WHILE": true,
}
