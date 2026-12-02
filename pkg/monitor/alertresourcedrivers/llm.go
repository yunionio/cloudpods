// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package alertresourcedrivers

import (
	"yunion.io/x/onecloud/pkg/apis/monitor"
	"yunion.io/x/onecloud/pkg/monitor/models"
)

func init() {
	models.RegisterAlertResourceDriverFactory(new(llmDriverF))
}

type llmDriverF struct{}

func (d llmDriverF) GetType() monitor.AlertResourceType {
	return monitor.AlertResourceTypeLLM
}

const (
	LLM_TAG_LLM_ID   = "llm_id"
	LLM_TAG_LLM_NAME = "llm_name"
)

// IsEvalMatched matches alert series collected from llm_* measurements, which
// always carry both llm_id and llm_name tags.
func (d llmDriverF) IsEvalMatched(input monitor.EvalMatch) bool {
	tags := input.Tags
	_, hasId := tags[LLM_TAG_LLM_ID]
	_, hasName := tags[LLM_TAG_LLM_NAME]
	return hasId && hasName
}

func (d llmDriverF) GetDriver(input monitor.EvalMatch) models.IAlertResourceDriver {
	return &llmDriver{
		llmDriverF: &d,
		match:      input,
	}
}

type llmDriver struct {
	*llmDriverF

	match monitor.EvalMatch
}

func (d llmDriver) GetUniqCond() *models.AlertResourceUniqCond {
	return &models.AlertResourceUniqCond{
		Type: d.GetType(),
		Name: d.match.Tags[LLM_TAG_LLM_NAME],
	}
}
