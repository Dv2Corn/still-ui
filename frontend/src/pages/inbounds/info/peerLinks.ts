import type { HostRecord } from '@/schemas/api/host';
import { hostLinksClosed, withHostEndpoints } from '@/lib/hosts/host-link';
import { inboundFromDb } from '@/lib/xray/inbound-from-db';
import {
  type GenTunnelFanoutInput,
  genAmneziaWGPeerConfigs,
  genAmneziaWGPeerLinks,
  genWireguardPeerConfigs,
  genWireguardPeerLinks,
  preferPublicHost,
} from '@/lib/xray/inbound-link';

import type { DBInboundLike } from './types';

export function infoLinkInput(
  dbInbound: DBInboundLike,
  hosts: HostRecord[],
  nodeAddress = '',
  publicHost = '',
  peerOffset = 0,
  peerEndpoints?: GenTunnelFanoutInput['peerEndpoints'],
): GenTunnelFanoutInput | undefined {
  const baseInbound = inboundFromDb(dbInbound);
  if (hostLinksClosed(baseInbound, dbInbound.id, hosts)) return undefined;
  const fallbackHostname = preferPublicHost(window.location.hostname, publicHost);
  return {
    inbound: withHostEndpoints(baseInbound, dbInbound.id, hosts, nodeAddress, fallbackHostname),
    remark: dbInbound.remark,
    hostOverride: nodeAddress,
    fallbackHostname,
    peerOffset,
    peerEndpoints,
  };
}

// amneziaWGAllowedIPs: backend "local sites direct" AllowedIPs; absent = full tunnel.
export function tunnelInfoOutputs(input?: GenTunnelFanoutInput, amneziaWGAllowedIPs?: string) {
  switch (input?.inbound.protocol) {
    case 'wireguard':
      return { configs: genWireguardPeerConfigs(input), links: genWireguardPeerLinks(input) };
    case 'amneziawg': {
      const awg = { ...input, amneziaWGAllowedIPs };
      return { configs: genAmneziaWGPeerConfigs(awg), links: genAmneziaWGPeerLinks(awg) };
    }
    default:
      return { configs: [], links: [] };
  }
}
