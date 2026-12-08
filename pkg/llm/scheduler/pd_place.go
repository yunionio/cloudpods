package scheduler

// PDHostFree is one host's remaining GPUs while PD roles are placed.
type PDHostFree struct {
	HostId   string
	FreeGPUs int
}

// PickPDHost chooses a host for one PD role unit.
// Spread prefers a host that does not already run the other role, then more
// free GPUs. Binpack prefers a host already in use, then fewer free GPUs.
// hostRoles maps host id to the roles already placed there.
// An empty strategy is spread. Equal candidates pick the smaller host id.
func PickPDHost(hosts []PDHostFree, need int, role, strategy string, hostRoles map[string]map[string]bool) (string, bool) {
	if need <= 0 {
		return "", false
	}
	best := ""
	for _, host := range hosts {
		if host.HostId == "" || host.FreeGPUs < need {
			continue
		}
		if pdHostBetter(host.HostId, best, host.FreeGPUs, freeOf(hosts, best), role, strategy, hostRoles) {
			best = host.HostId
		}
	}
	return best, best != ""
}

func freeOf(hosts []PDHostFree, id string) int {
	for _, host := range hosts {
		if host.HostId == id {
			return host.FreeGPUs
		}
	}
	return 0
}

func pdHostBetter(id, best string, freeID, freeBest int, role, strategy string, hostRoles map[string]map[string]bool) bool {
	if best == "" {
		return true
	}
	if strategy == PlacementBinpack {
		usedID := len(hostRoles[id]) > 0
		usedBest := len(hostRoles[best]) > 0
		if usedID != usedBest {
			return usedID
		}
		if freeID != freeBest {
			return freeID < freeBest
		}
		return id < best
	}
	otherID := pdHostHasOtherRole(hostRoles[id], role)
	otherBest := pdHostHasOtherRole(hostRoles[best], role)
	if otherID != otherBest {
		return !otherID
	}
	if freeID != freeBest {
		return freeID > freeBest
	}
	return id < best
}

func pdHostHasOtherRole(roles map[string]bool, role string) bool {
	for other := range roles {
		if other != role {
			return true
		}
	}
	return false
}
