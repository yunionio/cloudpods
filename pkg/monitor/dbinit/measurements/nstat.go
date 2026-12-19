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

package measurements

import "yunion.io/x/onecloud/pkg/apis/monitor"

// nstat lists commonly used fields from the telegraf nstat input.
// Field names match the plugin output, which concatenates the /proc/net/snmp
// and /proc/net/netstat prefix with the counter name (for example TcpExt +
// ListenOverflows). UdpLite, MPTCP and obsolete ICMP type counters are omitted.
var nstat = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "nstat",
			DisplayName:  "Kernel SNMP network statistics",
			ResourceType: monitor.METRIC_RES_TYPE_HOST,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
		{
			Name:         "agent_nstat",
			DisplayName:  "Kernel SNMP network statistics",
			ResourceType: monitor.METRIC_RES_TYPE_AGENT,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{
			Name:        "TcpActiveOpens",
			DisplayName: "TCP active connection opens",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpPassiveOpens",
			DisplayName: "TCP passive connection opens",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpAttemptFails",
			DisplayName: "TCP failed connection attempts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpEstabResets",
			DisplayName: "TCP established connection resets",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpCurrEstab",
			DisplayName: "Current established TCP connections",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpInSegs",
			DisplayName: "TCP segments received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpOutSegs",
			DisplayName: "TCP segments sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpRetransSegs",
			DisplayName: "TCP segments retransmitted",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpInErrs",
			DisplayName: "TCP segments received in error",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpOutRsts",
			DisplayName: "TCP segments sent with the RST flag",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpInCsumErrors",
			DisplayName: "TCP checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpInDatagrams",
			DisplayName: "UDP datagrams received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpNoPorts",
			DisplayName: "UDP datagrams received for closed ports",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpInErrors",
			DisplayName: "UDP receive errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpOutDatagrams",
			DisplayName: "UDP datagrams sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpRcvbufErrors",
			DisplayName: "UDP receive buffer errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpSndbufErrors",
			DisplayName: "UDP send buffer errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpInCsumErrors",
			DisplayName: "UDP checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "UdpIgnoredMulti",
			DisplayName: "UDP multicast datagrams ignored",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6InDatagrams",
			DisplayName: "UDPv6 datagrams received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6NoPorts",
			DisplayName: "UDPv6 datagrams received for closed ports",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6InErrors",
			DisplayName: "UDPv6 receive errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6OutDatagrams",
			DisplayName: "UDPv6 datagrams sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6RcvbufErrors",
			DisplayName: "UDPv6 receive buffer errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6SndbufErrors",
			DisplayName: "UDPv6 send buffer errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6InCsumErrors",
			DisplayName: "UDPv6 checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Udp6IgnoredMulti",
			DisplayName: "UDPv6 multicast datagrams ignored",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInReceives",
			DisplayName: "IP packets received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInHdrErrors",
			DisplayName: "IP packets discarded for header errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInAddrErrors",
			DisplayName: "IP packets discarded for address errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpForwDatagrams",
			DisplayName: "IP datagrams forwarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInUnknownProtos",
			DisplayName: "IP packets discarded for unknown protocol",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInDiscards",
			DisplayName: "IP inbound packets discarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpInDelivers",
			DisplayName: "IP datagrams delivered to upper layers",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpOutRequests",
			DisplayName: "IP datagrams supplied for transmission",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpOutDiscards",
			DisplayName: "IP outbound packets discarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpOutNoRoutes",
			DisplayName: "IP packets discarded for no route",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpReasmTimeout",
			DisplayName: "IP reassembly timeouts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpReasmReqds",
			DisplayName: "IP fragments received needing reassembly",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpReasmOKs",
			DisplayName: "IP datagrams successfully reassembled",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpReasmFails",
			DisplayName: "IP reassembly failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpFragOKs",
			DisplayName: "IP datagrams successfully fragmented",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpFragFails",
			DisplayName: "IP fragmentation failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpFragCreates",
			DisplayName: "IP fragments created",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InReceives",
			DisplayName: "IPv6 packets received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InHdrErrors",
			DisplayName: "IPv6 packets discarded for header errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InAddrErrors",
			DisplayName: "IPv6 packets discarded for address errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InUnknownProtos",
			DisplayName: "IPv6 packets discarded for unknown protocol",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InTooBigErrors",
			DisplayName: "IPv6 packets discarded as too big",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InDiscards",
			DisplayName: "IPv6 inbound packets discarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InDelivers",
			DisplayName: "IPv6 datagrams delivered to upper layers",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InNoRoutes",
			DisplayName: "IPv6 packets discarded for no route on input",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6OutRequests",
			DisplayName: "IPv6 datagrams supplied for transmission",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6OutForwDatagrams",
			DisplayName: "IPv6 datagrams forwarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6OutDiscards",
			DisplayName: "IPv6 outbound packets discarded",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6OutNoRoutes",
			DisplayName: "IPv6 packets discarded for no route",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6InOctets",
			DisplayName: "IPv6 octets received",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "Ip6OutOctets",
			DisplayName: "IPv6 octets sent",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "Ip6InMcastPkts",
			DisplayName: "IPv6 multicast packets received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6OutMcastPkts",
			DisplayName: "IPv6 multicast packets sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6ReasmTimeout",
			DisplayName: "IPv6 reassembly timeouts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6ReasmReqds",
			DisplayName: "IPv6 fragments received needing reassembly",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6ReasmOKs",
			DisplayName: "IPv6 datagrams successfully reassembled",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6ReasmFails",
			DisplayName: "IPv6 reassembly failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6FragOKs",
			DisplayName: "IPv6 datagrams successfully fragmented",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6FragFails",
			DisplayName: "IPv6 fragmentation failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Ip6FragCreates",
			DisplayName: "IPv6 fragments created",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInMsgs",
			DisplayName: "ICMP messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInErrors",
			DisplayName: "ICMP messages received with errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInCsumErrors",
			DisplayName: "ICMP checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInDestUnreachs",
			DisplayName: "ICMP destination unreachable messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInTimeExcds",
			DisplayName: "ICMP time exceeded messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInParmProbs",
			DisplayName: "ICMP parameter problem messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInEchos",
			DisplayName: "ICMP echo requests received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpInEchoReps",
			DisplayName: "ICMP echo replies received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutMsgs",
			DisplayName: "ICMP messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutErrors",
			DisplayName: "ICMP messages not sent because of errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutDestUnreachs",
			DisplayName: "ICMP destination unreachable messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutTimeExcds",
			DisplayName: "ICMP time exceeded messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutEchos",
			DisplayName: "ICMP echo requests sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IcmpOutEchoReps",
			DisplayName: "ICMP echo replies sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InMsgs",
			DisplayName: "ICMPv6 messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InErrors",
			DisplayName: "ICMPv6 messages received with errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InCsumErrors",
			DisplayName: "ICMPv6 checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InDestUnreachs",
			DisplayName: "ICMPv6 destination unreachable messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InPktTooBigs",
			DisplayName: "ICMPv6 packet too big messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InTimeExcds",
			DisplayName: "ICMPv6 time exceeded messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InParmProblems",
			DisplayName: "ICMPv6 parameter problem messages received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InEchos",
			DisplayName: "ICMPv6 echo requests received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InEchoReplies",
			DisplayName: "ICMPv6 echo replies received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InNeighborSolicits",
			DisplayName: "ICMPv6 neighbor solicitations received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6InNeighborAdvertisements",
			DisplayName: "ICMPv6 neighbor advertisements received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutMsgs",
			DisplayName: "ICMPv6 messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutErrors",
			DisplayName: "ICMPv6 messages not sent because of errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutDestUnreachs",
			DisplayName: "ICMPv6 destination unreachable messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutPktTooBigs",
			DisplayName: "ICMPv6 packet too big messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutTimeExcds",
			DisplayName: "ICMPv6 time exceeded messages sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutEchos",
			DisplayName: "ICMPv6 echo requests sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutEchoReplies",
			DisplayName: "ICMPv6 echo replies sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutNeighborSolicits",
			DisplayName: "ICMPv6 neighbor solicitations sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "Icmp6OutNeighborAdvertisements",
			DisplayName: "ICMPv6 neighbor advertisements sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtListenOverflows",
			DisplayName: "TCP listen queue overflows",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtListenDrops",
			DisplayName: "TCP SYNs dropped because the listen queue is full",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtSyncookiesSent",
			DisplayName: "TCP SYN cookies sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtSyncookiesRecv",
			DisplayName: "TCP SYN cookies received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtSyncookiesFailed",
			DisplayName: "TCP SYN cookies failed validation",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSynRetrans",
			DisplayName: "TCP SYN retransmissions",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFastRetrans",
			DisplayName: "TCP fast retransmissions",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSlowStartRetrans",
			DisplayName: "TCP retransmissions in slow start",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPForwardRetrans",
			DisplayName: "TCP forward retransmissions",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPRetransFail",
			DisplayName: "TCP retransmission failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPTimeouts",
			DisplayName: "TCP retransmission timeouts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPLossProbes",
			DisplayName: "TCP tail loss probes sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPLossProbeRecovery",
			DisplayName: "TCP losses recovered by tail loss probes",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSpuriousRTOs",
			DisplayName: "TCP spurious retransmission timeouts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPAbortOnData",
			DisplayName: "TCP connections aborted while data was outstanding",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPAbortOnClose",
			DisplayName: "TCP connections aborted on close",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPAbortOnMemory",
			DisplayName: "TCP connections aborted for memory pressure",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPAbortOnTimeout",
			DisplayName: "TCP connections aborted on timeout",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPAbortOnLinger",
			DisplayName: "TCP connections aborted by linger",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPBacklogDrop",
			DisplayName: "TCP packets dropped from the socket backlog",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPReqQFullDoCookies",
			DisplayName: "TCP SYN cookies sent because the request queue was full",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPReqQFullDrop",
			DisplayName: "TCP SYNs dropped because the request queue was full",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPOFOQueue",
			DisplayName: "TCP out-of-order segments queued",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPOFODrop",
			DisplayName: "TCP out-of-order segments dropped",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPOFOMerge",
			DisplayName: "TCP out-of-order segments merged",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtPruneCalled",
			DisplayName: "TCP times the out-of-order queue was pruned",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtRcvPruned",
			DisplayName: "TCP packets pruned from the receive queue",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtOfoPruned",
			DisplayName: "TCP packets pruned from the out-of-order queue",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPRcvCollapsed",
			DisplayName: "TCP packets collapsed in the receive queue",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPMemoryPressures",
			DisplayName: "TCP times memory pressure was entered",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtPFMemallocDrop",
			DisplayName: "Packets dropped under memory allocation pressure",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFromZeroWindowAdv",
			DisplayName: "TCP transitions from a zero window advertisement",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPToZeroWindowAdv",
			DisplayName: "TCP transitions to a zero window advertisement",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPWantZeroWindowAdv",
			DisplayName: "TCP times a zero window was wanted",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPZeroWindowDrop",
			DisplayName: "TCP packets dropped because of a zero window",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPKeepAlive",
			DisplayName: "TCP keepalive probes sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPWinProbe",
			DisplayName: "TCP zero-window probes sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPOrigDataSent",
			DisplayName: "TCP original data segments sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPDelivered",
			DisplayName: "TCP packets delivered to the application",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtDelayedACKs",
			DisplayName: "TCP delayed ACKs sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtDelayedACKLost",
			DisplayName: "TCP delayed ACKs lost",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtEmbryonicRsts",
			DisplayName: "TCP embryonic connections reset",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTW",
			DisplayName: "TCP connections that entered TIME_WAIT",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTWRecycled",
			DisplayName: "TCP TIME_WAIT sockets recycled",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPTimeWaitOverflow",
			DisplayName: "TCP TIME_WAIT bucket overflows",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPChallengeACK",
			DisplayName: "TCP challenge ACKs sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSYNChallenge",
			DisplayName: "TCP challenge ACKs sent in response to SYN",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtPAWSEstab",
			DisplayName: "TCP packets dropped by PAWS on established sockets",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtLockDroppedIcmps",
			DisplayName: "ICMP packets dropped because the socket lock was held",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtOutOfWindowIcmps",
			DisplayName: "ICMP packets ignored as out of window",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtIPReversePathFilter",
			DisplayName: "Packets dropped by reverse path filtering",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPMinTTLDrop",
			DisplayName: "TCP packets dropped for TTL below the minimum",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSackRecovery",
			DisplayName: "TCP recoveries using SACK",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPSackRecoveryFail",
			DisplayName: "TCP SACK recoveries that failed",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPRenoRecovery",
			DisplayName: "TCP recoveries using Reno",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFastOpenActive",
			DisplayName: "TCP Fast Open active connection attempts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFastOpenActiveFail",
			DisplayName: "TCP Fast Open active connection failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFastOpenPassive",
			DisplayName: "TCP Fast Open passive connection accepts",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPFastOpenPassiveFail",
			DisplayName: "TCP Fast Open passive connection failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPMTUPFail",
			DisplayName: "TCP MTU probing failures",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "TcpExtTCPMTUPSuccess",
			DisplayName: "TCP MTU probing successes",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInOctets",
			DisplayName: "IP octets received",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtOutOctets",
			DisplayName: "IP octets sent",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtInNoRoutes",
			DisplayName: "IP packets received with no route",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInTruncatedPkts",
			DisplayName: "IP packets truncated on receive",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInCsumErrors",
			DisplayName: "IP checksum errors",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInMcastPkts",
			DisplayName: "IP multicast packets received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtOutMcastPkts",
			DisplayName: "IP multicast packets sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInBcastPkts",
			DisplayName: "IP broadcast packets received",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtOutBcastPkts",
			DisplayName: "IP broadcast packets sent",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInMcastOctets",
			DisplayName: "IP multicast octets received",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtOutMcastOctets",
			DisplayName: "IP multicast octets sent",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtInBcastOctets",
			DisplayName: "IP broadcast octets received",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtOutBcastOctets",
			DisplayName: "IP broadcast octets sent",
			Unit:        monitor.METRIC_UNIT_BYTE,
		},
		{
			Name:        "IpExtInNoECTPkts",
			DisplayName: "IP packets received without ECN",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInECT1Pkts",
			DisplayName: "IP packets received with ECT(1)",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInECT0Pkts",
			DisplayName: "IP packets received with ECT(0)",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
		{
			Name:        "IpExtInCEPkts",
			DisplayName: "IP packets received with CE congestion marks",
			Unit:        monitor.METRIC_UNIT_COUNT,
		},
	},
}
