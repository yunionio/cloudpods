package compute

const (
	GPUMemoryAllocationKindWorkload = "workload"
	GPUMemoryAllocationKindOther    = "other"
)

type GPUMemorySlice struct {
	Id           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	ClaimMB      int64  `json:"claim_mb"`
	ActualUsedMB *int64 `json:"actual_used_mb"`
}

type GPUMemoryDistribution struct {
	Mode               string           `json:"mode"`
	CapacityMB         int64            `json:"capacity_mb"`
	BookedMB           int64            `json:"booked_mb"`
	UnallocatedMB      int64            `json:"unallocated_mb"`
	OvercommitMB       int64            `json:"overcommit_mb"`
	Slices             []GPUMemorySlice `json:"slices"`
	PerSliceActual     bool             `json:"per_slice_actual"`
	MeasuredUsedMB     *int64           `json:"measured_used_mb"`
	MeasuredFreeMB     *int64           `json:"measured_free_mb"`
	UnattributedUsedMB *int64           `json:"unattributed_used_mb"`
}

type IsolatedDeviceMemoryDistribution struct {
	DeviceId     string                 `json:"device_id"`
	SharingMode  string                 `json:"sharing_mode"`
	Distribution *GPUMemoryDistribution `json:"distribution"`
}
