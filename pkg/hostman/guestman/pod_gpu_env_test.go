package guestman

import (
	"testing"

	"yunion.io/x/onecloud/pkg/apis"
	hostapi "yunion.io/x/onecloud/pkg/apis/host"
)

func TestContainerSpecRequestsNvidiaDevices(t *testing.T) {
	cases := []struct {
		name string
		envs []*apis.ContainerKeyValue
		want bool
	}{
		{name: "no envs", want: false},
		{name: "all", envs: []*apis.ContainerKeyValue{{Key: "NVIDIA_VISIBLE_DEVICES", Value: "all"}}, want: true},
		{name: "lowercase key", envs: []*apis.ContainerKeyValue{{Key: "nvidia_visible_devices", Value: "all"}}, want: true},
		{name: "gpu uuid", envs: []*apis.ContainerKeyValue{{Key: "NVIDIA_VISIBLE_DEVICES", Value: "GPU-1234"}}, want: true},
		{name: "void", envs: []*apis.ContainerKeyValue{{Key: "NVIDIA_VISIBLE_DEVICES", Value: "void"}}, want: false},
		{name: "empty", envs: []*apis.ContainerKeyValue{{Key: "NVIDIA_VISIBLE_DEVICES", Value: ""}}, want: false},
		{name: "other env", envs: []*apis.ContainerKeyValue{{Key: "FOO", Value: "bar"}}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := &hostapi.ContainerSpec{
				ContainerSpec: apis.ContainerSpec{Envs: tc.envs},
			}
			if got := containerSpecRequestsNvidiaDevices(spec); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
