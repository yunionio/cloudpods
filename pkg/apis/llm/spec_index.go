package llm

import "strings"

// SpecIndexKind is the value type of one filterable LLMSpec attribute.
type SpecIndexKind string

const (
	SpecIndexKindString SpecIndexKind = "string"
	SpecIndexKindInt    SpecIndexKind = "int"
)

// SpecIndexField declares a logical filter key backed by an LLMSpec path.
// Adding a new filterable attribute only requires a registry entry and a
// matching entry in the projection function; the index table is unchanged.
type SpecIndexField struct {
	Key  string
	Kind SpecIndexKind
}

// LLMSpecIndexFields is the registry of filterable spec attributes.
var LLMSpecIndexFields = []SpecIndexField{
	{Key: "dist_role", Kind: SpecIndexKindString},
	{Key: "dist_rank", Kind: SpecIndexKindInt},
	{Key: "dist_nnodes", Kind: SpecIndexKindInt},
	{Key: "dist_group", Kind: SpecIndexKindInt},
	{Key: "dist_leader_id", Kind: SpecIndexKindString},
	{Key: "pd_role", Kind: SpecIndexKindString},
	{Key: "lmcache_role", Kind: SpecIndexKindString},
}

// LookupSpecIndexField returns the registry entry for key.
func LookupSpecIndexField(key string) (SpecIndexField, bool) {
	key = strings.TrimSpace(strings.ToLower(key))
	for _, f := range LLMSpecIndexFields {
		if f.Key == key {
			return f, true
		}
	}
	return SpecIndexField{}, false
}

// SpecIndexValue is one projected index value. Int values carry IsInt so a
// meaningful zero (dist_group=0, dist_rank=0) is not confused with "unset".
type SpecIndexValue struct {
	Str   string
	Int   int
	IsInt bool
}

func SpecStr(v string) SpecIndexValue {
	return SpecIndexValue{Str: strings.TrimSpace(strings.ToLower(v))}
}

func SpecInt(v int) SpecIndexValue {
	return SpecIndexValue{Int: v, IsInt: true}
}
