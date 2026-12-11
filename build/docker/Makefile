REGISTRY ?= "registry.cn-beijing.aliyuncs.com/yunionio"
DOCKER_BUILD = docker build -t $(REGISTRY)
DOCKER_BUILDX = docker buildx build --platform linux/arm64,linux/amd64,linux/riscv64 --push -t $(REGISTRY)
DOCKER_BUILDX_BM = docker buildx build --platform linux/arm64,linux/amd64 --push -t $(REGISTRY)


debian10-base:
	docker buildx build --platform linux/arm64,linux/amd64 --push \
		-t registry.cn-beijing.aliyuncs.com/yunionio/debian10-base:1.0 -f ./Dockerfile.debian-base .

ONECLOUD_BASE_VERSION = v0.3-3.13.5
ONECLOUD_BASE_VERSION_3-15-4 = v3.15.4-0
ONECLOUD_BASE_VERSION_3-22-2 = 3.22.2-0

onecloud-base:
	$(DOCKER_BUILDX)/onecloud-base:$(ONECLOUD_BASE_VERSION) -f ./Dockerfile.onecloud-base .
onecloud-base-3-15-4:
	$(DOCKER_BUILDX)/onecloud-base:$(ONECLOUD_BASE_VERSION_3-15-4) -f ./Dockerfile.onecloud-base-3-15-4 .
onecloud-base-3-22-2:
	$(DOCKER_BUILDX)/onecloud-base:$(ONECLOUD_BASE_VERSION_3-22-2) -f ./Dockerfile.onecloud-base-3-22-2 .

ANSIBLESERVER_BASE = 3.22.2-0

ansibleserver-base:
	$(DOCKER_BUILDX)/ansibleserver-base:$(ANSIBLESERVER_BASE) -f ./Dockerfile.ansibleserver-base .

CLIMC_BASE_VERSION = 20230731.5
CLIMC_BASE_VERSION_3-22-2 = 3.22.2-2

climc-base:
	$(DOCKER_BUILDX)/climc-base:$(CLIMC_BASE_VERSION) -f ./Dockerfile.climc-base .

climc-base-3-22-2:
	$(DOCKER_BUILDX)/climc-base:$(CLIMC_BASE_VERSION_3-22-2) -f ./Dockerfile.climc-base-3-22-2 .

KUBECTL_VERSION_3-22-2 = 3.22.2-1
kubectl:
	$(DOCKER_BUILDX)/kubectl:$(KUBECTL_VERSION_3-22-2) -f ./Dockerfile.kubectl .

WEBCONSOLE_BASE_VERSION_3-22-2 = 3.22.2-1
webconsole-base:
	$(DOCKER_BUILDX)/webconsole-base:$(WEBCONSOLE_BASE_VERSION_3-22-2) -f ./Dockerfile.webconsole-base .

BAREMETAL_BASE_VERSION = v0.3.9-20261013.0
BAREMETAL_IPMITOOL_TAG = 20261109-ipmitool

baremetal-ipmitool:
	$(DOCKER_BUILDX)/baremetal-base:$(BAREMETAL_IPMITOOL_TAG) -f ./Dockerfile.baremetal-ipmitool .

FEDORA_RISCV64_VERSION = 42
fedora-riscv64-base:
	wget -q https://dl.fedoraproject.org/pub/alt/risc-v/release/$(FEDORA_RISCV64_VERSION)/Container/riscv64/images/Fedora-Container-Base-Generic-$(FEDORA_RISCV64_VERSION).20250414-8635a3a5bfcd.riscv64.oci.tar.xz && \
	xz -d Fedora-Container-Base-Generic-$(FEDORA_RISCV64_VERSION).20250414-8635a3a5bfcd.riscv64.oci.tar.xz && \
	skopeo copy oci-archive:Fedora-Container-Base-Generic-$(FEDORA_RISCV64_VERSION).20250414-8635a3a5bfcd.riscv64.oci.tar docker-daemon:fedora-riscv64:$(FEDORA_RISCV64_VERSION) && \
	rm -f Fedora-Container-Base-Generic-$(FEDORA_RISCV64_VERSION).20250414-8635a3a5bfcd.riscv64.oci.tar

baremetal-base-riscv: fedora-riscv64-base
         $(DOCKER_BUILDX)/baremetal-base:$(BAREMETAL_BASE_VERSION) -f ./Dockerfile.baremetal-base-riscv .
         #docker push $(REGISTRY)/baremetal-base:$(BAREMETAL_BASE_VERSION)

# TODO: support riscv64 for baremetal-base
baremetal-base:
	$(DOCKER_BUILDX_BM)/baremetal-base:$(BAREMETAL_BASE_VERSION) -f ./Dockerfile.baremetal-base .
	#docker push $(REGISTRY)/baremetal-base:$(BAREMETAL_BASE_VERSION)

TORRENT_VERSION = 20210815.0
TORRENT_VERSION_3-22-2 = 3.22.2-0
torrent:
	$(DOCKER_BUILDX)/torrent:$(TORRENT_VERSION) -f ./Dockerfile.torrent .

GLANCE_BASE_VERSION = v0.0.1
GLANCE_BASE_VERSION_3-22-2 = 3.22.2-0
glance-base:
	$(DOCKER_BUILDX)/glance-base:$(GLANCE_BASE_VERSION) -f ./Dockerfile.glance-base .

glance-base-3-22-2:
	$(DOCKER_BUILDX)/glance-base:$(GLANCE_BASE_VERSION_3-22-2) -f ./Dockerfile.glance-base .


LBAGENT_BASE_VERSION = v0.0.5
lbagent-base:
	$(DOCKER_BUILDX)/lbagent-base:$(LBAGENT_BASE_VERSION) -f ./Dockerfile.lbagent-base .

GUACD_VERSION=1.6.0
guacd:
	$(DOCKER_BUILDX)/guacd:$(GUACD_VERSION) -f ./Dockerfile.guacd .

# EvalScope capability-evaluation runner. amd64+arm64 only: the python:3.12-slim
# base and EvalScope wheels are not published for riscv64.
# .PHONY is required: this directory also contains ./evalscope/ (smoke datasets),
# and without it Make treats that directory as an already-built target.
EVALSCOPE_VERSION ?= 1.15.1
PIP_INDEX_URL ?=
# Set PREFETCH_DATASETS=0 for a thin image that still hits ModelScope at runtime.
PREFETCH_DATASETS ?= 1
.PHONY: evalscope
evalscope:
	docker buildx build --platform linux/arm64,linux/amd64 --push \
		--build-arg EVALSCOPE_VERSION=$(EVALSCOPE_VERSION) \
		--build-arg PREFETCH_DATASETS=$(PREFETCH_DATASETS) \
		$(if $(PIP_INDEX_URL),--build-arg PIP_INDEX_URL=$(PIP_INDEX_URL),) \
		-t registry.cn-beijing.aliyuncs.com/cloudpods/evalscope:$(EVALSCOPE_VERSION) \
		-f ./Dockerfile.evalscope .

