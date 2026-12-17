package models

import (
	"context"
	"strconv"
	"strings"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

func init() {
	GetLLMSpecIndexManager()
}

var llmSpecIndexManager *SLLMSpecIndexManager

// GetLLMSpecIndexManager returns the internal spec index manager. The table is
// created by EnsureAppSyncDB but never exposed through an API dispatcher.
func GetLLMSpecIndexManager() *SLLMSpecIndexManager {
	if llmSpecIndexManager != nil {
		return llmSpecIndexManager
	}
	llmSpecIndexManager = &SLLMSpecIndexManager{
		SModelBaseManager: db.NewModelBaseManager(
			SLLMSpecIndex{},
			"llm_spec_index_tbl",
			"llm_spec_index",
			"llm_spec_indexes",
		),
	}
	return llmSpecIndexManager
}

type SLLMSpecIndexManager struct {
	db.SModelBaseManager
}

// SLLMSpecIndex is one filterable spec attribute of one instance.
type SLLMSpecIndex struct {
	// Id is llm_id + ":" + key.
	Id       string `width:"192" charset:"ascii" primary:"true"`
	LLMId    string `width:"128" charset:"ascii" nullable:"false" index:"true"`
	Key      string `width:"64" charset:"ascii" nullable:"false" index:"true"`
	StrValue string `width:"256" charset:"utf8" nullable:"true" index:"true"`
	IntValue int    `nullable:"false" default:"0" index:"true"`
}

// ProjectLLMSpecIndex projects the effective membership into index key/values.
// It is backend-agnostic: vllm and sglang map to the same keys.
func ProjectLLMSpecIndex(llm *SLLM) map[string]api.SpecIndexValue {
	out := map[string]api.SpecIndexValue{}
	if llm == nil {
		return out
	}
	d := llm.Dist()
	if !d.IsZero() {
		if d.Role != "" {
			out["dist_role"] = api.SpecStr(d.Role)
		}
		out["dist_rank"] = api.SpecInt(d.Rank)
		out["dist_nnodes"] = api.SpecInt(d.Nnodes)
		out["dist_group"] = api.SpecInt(d.Group)
		if d.LeaderId != "" {
			out["dist_leader_id"] = api.SpecStr(d.LeaderId)
		}
	}
	if pd := llm.GetPDRole(); pd != "" {
		out["pd_role"] = api.SpecStr(pd)
	}
	if role := llm.CacheRole(); role != "" {
		out["lmcache_role"] = api.SpecStr(role)
	}
	return out
}

// SyncLLMSpecIndex replaces the index rows of one instance.
func SyncLLMSpecIndex(ctx context.Context, llm *SLLM) error {
	if llm == nil || llm.Id == "" {
		return nil
	}
	mgr := GetLLMSpecIndexManager()
	if err := mgr.TableSpec().GetTableSpec().DeleteFrom(map[string]interface{}{"llm_id": llm.Id}); err != nil {
		return errors.Wrap(err, "delete spec index")
	}
	for key, val := range ProjectLLMSpecIndex(llm) {
		row := &SLLMSpecIndex{
			Id:       llm.Id + ":" + key,
			LLMId:    llm.Id,
			Key:      key,
			StrValue: val.Str,
			IntValue: val.Int,
		}
		if err := mgr.TableSpec().GetTableSpec().Insert(row); err != nil {
			return errors.Wrapf(err, "insert spec index %s", key)
		}
	}
	return nil
}

// RebuildLLMSpecIndexes rebuilds the index for every instance.
func RebuildLLMSpecIndexes(ctx context.Context) error {
	var llms []SLLM
	if err := db.FetchModelObjects(GetLLMManager(), GetLLMManager().Query(), &llms); err != nil {
		return errors.Wrap(err, "list llms for index rebuild")
	}
	for i := range llms {
		if err := SyncLLMSpecIndex(ctx, &llms[i]); err != nil {
			return err
		}
	}
	return nil
}

// FilterBySpecIndex adds an index condition.
func FilterBySpecIndex(q *sqlchemy.SQuery, key string, val api.SpecIndexValue) *sqlchemy.SQuery {
	key = strings.ToLower(strings.TrimSpace(key))
	sub := GetLLMSpecIndexManager().Query("llm_id").Equals("key", key)
	if val.IsInt {
		sub = sub.Equals("int_value", val.Int)
	} else {
		sub = sub.Equals("str_value", val.Str)
	}
	return q.Filter(sqlchemy.In(q.Field("id"), sub.SubQuery()))
}

// SpecIndexFilter is one parsed generic spec filter.
type SpecIndexFilter struct {
	Key   string
	Value api.SpecIndexValue
}

// ParseSpecFilters parses key:value / key=value pairs against the registry.
func ParseSpecFilters(items []string) ([]SpecIndexFilter, error) {
	out := make([]SpecIndexFilter, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		idx := strings.IndexAny(item, ":=")
		if idx <= 0 || idx == len(item)-1 {
			return nil, errors.Errorf("invalid spec filter %q, want key:value", item)
		}
		key := strings.ToLower(strings.TrimSpace(item[:idx]))
		value := strings.TrimSpace(item[idx+1:])
		field, ok := api.LookupSpecIndexField(key)
		if !ok {
			return nil, errors.Errorf("unknown spec filter %q", key)
		}
		switch field.Kind {
		case api.SpecIndexKindInt:
			n, err := strconv.Atoi(value)
			if err != nil {
				return nil, errors.Errorf("spec filter %s must be an integer", key)
			}
			out = append(out, SpecIndexFilter{Key: key, Value: api.SpecInt(n)})
		default:
			out = append(out, SpecIndexFilter{Key: key, Value: api.SpecStr(value)})
		}
	}
	return out, nil
}
