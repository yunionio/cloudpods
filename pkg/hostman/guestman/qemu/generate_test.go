package qemu

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/guestman/desc"
)

func TestGenerateCdromJsonOptions(t *testing.T) {
	bootIndex := int8(0)
	negativeBootIndex := int8(-1)
	tests := []struct {
		name    string
		cdrom   *desc.SGuestCdrom
		disks   []*desc.SGuestDisk
		machine string
		want    map[string]interface{}
	}{
		{
			name: "IDE with media",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Path: "/test.iso", BootIndex: &bootIndex,
				Ide: &desc.IDEDevice{DevType: "ide-cd"}},
			want: map[string]interface{}{"driver": "ide-cd", "drive": "cd0", "bus": "ide.1", "bootindex": float64(0)},
		},
		{
			name: "empty IDE omits boot index",
			cdrom: &desc.SGuestCdrom{Id: "cd0", BootIndex: &bootIndex,
				Ide: &desc.IDEDevice{DevType: "ide-cd"}},
			want: map[string]interface{}{"driver": "ide-cd", "drive": "cd0", "bus": "ide.1"},
		},
		{
			name: "Q35 without IDE disks",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Path: "/test.iso", BootIndex: &negativeBootIndex,
				Ide: &desc.IDEDevice{DevType: "ide-cd"}},
			machine: api.VM_MACHINE_TYPE_Q35,
			want:    map[string]interface{}{"driver": "ide-cd", "drive": "cd0", "bus": "ide.1"},
		},
		{
			name:  "Q35 counts only IDE disks",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Path: "/test.iso", Ide: &desc.IDEDevice{DevType: "ide-cd"}},
			disks: []*desc.SGuestDisk{
				{GuestdiskJsonDesc: api.GuestdiskJsonDesc{Driver: DISK_DRIVER_IDE}},
				{GuestdiskJsonDesc: api.GuestdiskJsonDesc{Driver: DISK_DRIVER_VIRTIO}},
				{GuestdiskJsonDesc: api.GuestdiskJsonDesc{Driver: DISK_DRIVER_IDE}},
			},
			machine: api.VM_MACHINE_TYPE_Q35,
			want:    map[string]interface{}{"driver": "ide-cd", "drive": "cd0", "bus": "ide.2"},
		},
		{
			name: "SCSI preserves options",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Path: "/test.iso", BootIndex: &bootIndex,
				Scsi: &desc.SCSIDevice{DevType: "scsi-cd", Id: "scsi-cd0", Options: map[string]interface{}{"bus": "scsi.0"}}},
			want: map[string]interface{}{"driver": "scsi-cd", "drive": "cd0", "id": "scsi-cd0", "bus": "scsi.0", "bootindex": float64(0)},
		},
		{
			name:  "empty SCSI is skipped",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Scsi: &desc.SCSIDevice{DevType: "scsi-cd"}},
		},
		{
			name:  "missing device is skipped",
			cdrom: &desc.SGuestCdrom{Id: "cd0", Path: "/test.iso"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cdrom.DriveOptions = map[string]string{"if": "none", "media": "cdrom"}
			opts := generateCdromOptions(newBaseOptions_x86_64(), []*desc.SGuestCdrom{tt.cdrom}, tt.disks, tt.machine)
			if tt.want == nil {
				if len(opts) != 0 {
					t.Fatalf("expected no options, got %v", opts)
				}
				return
			}
			if len(opts) != 2 {
				t.Fatalf("expected drive and device options, got %v", opts)
			}
			wantDrive := "-drive id=cd0" + desc.OptionsToString(tt.cdrom.DriveOptions)
			if tt.cdrom.Path != "" {
				wantDrive += ",file=" + tt.cdrom.Path
			}
			gotDriveParts := strings.Split(opts[0], ",")
			wantDriveParts := strings.Split(wantDrive, ",")
			sort.Strings(gotDriveParts)
			sort.Strings(wantDriveParts)
			if !reflect.DeepEqual(gotDriveParts, wantDriveParts) {
				t.Errorf("drive = %q, want %q", opts[0], wantDrive)
			}
			if !strings.HasPrefix(opts[1], "-device '") || !strings.HasSuffix(opts[1], "'") {
				t.Fatalf("unexpected device quoting: %q", opts[1])
			}
			payload := strings.TrimSuffix(strings.TrimPrefix(opts[1], "-device '"), "'")
			payload = strings.ReplaceAll(payload, "\\\"", "\"")
			var got map[string]interface{}
			if err := json.Unmarshal([]byte(payload), &got); err != nil {
				t.Fatalf("invalid device JSON: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("device = %v, want %v", got, tt.want)
			}
		})
	}
}
