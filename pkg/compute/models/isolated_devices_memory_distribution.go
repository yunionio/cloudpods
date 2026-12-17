package models

import (
	"context"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/compute/isolatedmonitor"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

var isolatedMonitorService isolatedmonitor.Service

func SetIsolatedMonitorService(service isolatedmonitor.Service) {
	isolatedMonitorService = service
}

func (dev *SIsolatedDevice) GetDetailsMemoryDistribution(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
) (*api.IsolatedDeviceMemoryDistribution, error) {
	if isolatedMonitorService == nil {
		return nil, httperrors.NewInternalServerError("isolated monitor service is not initialized")
	}
	return isolatedMonitorService.GetMemoryDistribution(ctx, userCred, dev.Id)
}
