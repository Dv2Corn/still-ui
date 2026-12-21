import { describe, expect, it } from 'vitest';

import { buildPresetInbound } from '@/lib/xray/inbound-presets';
import { formValuesToWirePayload, rawInboundToFormValues } from '@/lib/xray/inbound-form-adapter';
import { canEnableTlsFlow } from '@/lib/xray/protocol-capabilities';
import { InboundFormSchema } from '@/schemas/forms/inbound-form';

interface PresetStream {
  network: string;
  security: string;
  xhttpSettings: { path: string; mode: string; xPaddingBytes: string };
  realitySettings: {
    target: string;
    serverNames: string[];
    privateKey: string;
    shortIds: string[];
    settings: { publicKey: string; fingerprint: string };
  };
  tlsSettings: {
    certificates: Array<{ certificateFile: string; keyFile: string }>;
  };
}

// The preset goes through the same parse + wire step as the modal's Save.
function savedPreset(
  preset: Parameters<typeof buildPresetInbound>[0],
  edit: (stream: PresetStream) => void,
) {
  const raw = buildPresetInbound(preset);
  edit(raw.streamSettings as PresetStream);
  const parsed = InboundFormSchema.safeParse(rawInboundToFormValues(raw));
  if (!parsed.success) throw new Error(JSON.stringify(parsed.error.issues));
  const wire = formValuesToWirePayload(parsed.data);
  return { wire, stream: JSON.parse(wire.streamSettings) as PresetStream };
}

// The backend renders links from these fields. Its wire output is covered by
// internal/sub/{service_flow,xhttp_reality_e2e_linux,share_link_golden}_test.go.
describe('mobile-network presets', () => {
  it('VLESS REALITY preset saves the iOS fingerprint and allows Vision', () => {
    const { wire, stream } = savedPreset('ruMobileReality', ({ realitySettings: reality }) => {
      reality.target = 'www.example.com:443';
      reality.serverNames = ['www.example.com'];
      reality.privateKey = 'kOm2OyDh8mxa0k3WjUkLvgFzZh6dlx3ou5tycbS2c2I';
      reality.settings.publicKey = 'Zx1OSMYqtjtOAQ9dgK8-WCm76_2iLMiH0O2uqfUu2DU';
    });
    expect(wire).toMatchObject({ protocol: 'vless', port: 443 });
    expect(stream).toMatchObject({ network: 'tcp', security: 'reality' });
    const shortIds = stream.realitySettings.shortIds;
    expect(shortIds.length).toBeGreaterThan(0);
    for (const id of shortIds) expect(id).toMatch(/^(?:[0-9a-f]{2}){1,8}$/);

    expect(stream.realitySettings).toMatchObject({
      serverNames: ['www.example.com'],
      settings: { fingerprint: 'ios' },
    });
    expect(
      canEnableTlsFlow({
        protocol: wire.protocol,
        settings: JSON.parse(wire.settings),
        streamSettings: stream,
      }),
    ).toBe(true);
  });

  // Vision needs raw TCP: a vision client on this inbound would be refused by the server,
  // so its links must carry no flow; a fixed path would let anyone probe for the inbound.
  it('VLESS XHTTP REALITY preset saves the transport and disallows Vision', () => {
    const { wire, stream } = savedPreset('ruMobileXhttp', ({ realitySettings: reality }) => {
      reality.target = 'www.example.com:443';
      reality.serverNames = ['www.example.com'];
      reality.privateKey = 'kOm2OyDh8mxa0k3WjUkLvgFzZh6dlx3ou5tycbS2c2I';
      reality.settings.publicKey = 'Zx1OSMYqtjtOAQ9dgK8-WCm76_2iLMiH0O2uqfUu2DU';
    });
    expect(wire).toMatchObject({ protocol: 'vless', port: 443 });
    expect(stream).toMatchObject({
      network: 'xhttp',
      security: 'reality',
      xhttpSettings: { mode: 'auto', xPaddingBytes: '100-1000' },
    });
    const path = stream.xhttpSettings.path;
    expect(path).not.toBe('/');
    const again = buildPresetInbound('ruMobileXhttp').streamSettings as PresetStream;
    expect(again.xhttpSettings.path).not.toBe(path);

    expect(stream.realitySettings).toMatchObject({
      serverNames: ['www.example.com'],
      settings: { fingerprint: 'ios' },
    });
    expect(
      canEnableTlsFlow({
        protocol: wire.protocol,
        settings: JSON.parse(wire.settings),
        streamSettings: stream,
      }),
    ).toBe(false);
  });

  it('Hysteria2 preset listens on UDP 443 without Salamander', () => {
    const { wire, stream } = savedPreset('ruMobileHysteria', ({ tlsSettings }) => {
      const cert = tlsSettings.certificates[0];
      cert.certificateFile = '/etc/ssl/certs/h.crt';
      cert.keyFile = '/etc/ssl/private/h.key';
    });
    expect(wire).toMatchObject({ protocol: 'hysteria', port: 443 });
    expect(stream).toMatchObject({
      network: 'hysteria',
      security: 'tls',
      tlsSettings: { alpn: ['h3'] },
    });

    expect(JSON.parse(wire.settings)).toMatchObject({ version: 2 });
    expect(stream).not.toHaveProperty('finalmask.udp');
  });
});
