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

package loader

import (
	_ "yunion.io/x/onecloud/pkg/baremetal/console/dell"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/h3c"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/hp"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/huawei"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/lenovo"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/sugon"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/supermicro"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/xfusion"
	_ "yunion.io/x/onecloud/pkg/baremetal/console/zte"
)
