import { ConfigProvider } from 'antd';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { keys } from '@/api/queryKeys';
import NodesPage from '@/pages/nodes/NodesPage';
import { HttpUtil, Msg } from '@/utils';
import type { NodeRecord } from '@/schemas/node';
import { makeTestQueryClient, renderWithProviders } from './test-utils';

const state = vi.hoisted(() => ({
  nodes: [] as NodeRecord[],
  refetch: vi.fn(),
}));

vi.mock('@/api/queries/useNodesQuery', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/queries/useNodesQuery')>()),
  useNodeOverviewQuery: () => ({
    nodes: state.nodes,
    loading: false,
    fetched: true,
    fetchError: '',
    refetch: state.refetch,
  }),
}));
vi.mock('@/pages/nodes/NodeFormModal', () => ({ default: () => null }));
vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));

const mixedFleet: NodeRecord[] = [
  {
    id: 1,
    name: 'stable-behind',
    guid: 'g1',
    enable: true,
    status: 'online',
    panelVersion: '1.13.0',
  },
  {
    id: 2,
    name: 'stable-ahead',
    guid: 'g2',
    enable: true,
    status: 'online',
    panelVersion: '1.15.0',
  },
  {
    id: 3,
    name: 'dev-build',
    guid: 'g3',
    enable: true,
    status: 'online',
    panelVersion: 'dev+11111111',
  },
  {
    id: 5,
    name: 'third-party',
    guid: 'g5',
    enable: true,
    status: 'online',
    panelVersion: 'custom-1.0',
  },
  {
    id: 8,
    name: 'historic-340',
    guid: 'g9',
    enable: true,
    status: 'online',
    panelVersion: '3.4.0',
  },
  {
    id: 6,
    name: 'disabled-stable',
    guid: 'g6',
    enable: false,
    status: 'online',
    panelVersion: '1.13.0',
  },
  {
    id: 7,
    name: 'offline-stable',
    guid: 'g7',
    enable: true,
    status: 'offline',
    panelVersion: '1.13.0',
  },
  {
    id: 0,
    name: 'sub-node',
    guid: 'g8',
    transitive: true,
    enable: true,
    status: 'online',
    panelVersion: '1.13.0',
  },
];

beforeEach(() => {
  state.nodes = mixedFleet;
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('nodes page release-only panel updates', () => {
  it('fetches stable release metadata once, flags outdated still-ui nodes, and never offers dev channel', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) => {
      if (url === '/panel/api/server/getPanelUpdateInfo?channel=stable') {
        return new Msg(true, '', { channel: 'stable', latestVersion: 'v1.14.0' });
      }
      return new Msg(true, '', {});
    });
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValue(new Msg(true, '', [{ id: 1, name: 'stable-behind', ok: true }]));

    renderWithProviders(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <NodesPage />
      </ConfigProvider>,
    );

    await waitFor(() => {
      expect(screen.getAllByRole('button', { name: 'Update available' })).toHaveLength(1);
    });

    const requestedUrls = get.mock.calls.map(([u]) => u);
    expect(
      requestedUrls.filter((u) => u === '/panel/api/server/getPanelUpdateInfo?channel=stable'),
    ).toHaveLength(1);
    expect(requestedUrls).not.toContain('/panel/api/server/getPanelUpdateInfo?channel=dev');
    expect(requestedUrls).not.toContain('/panel/api/server/getPanelUpdateInfo');

    // Unsupported historic 3.4.0, dev+<sha>, and third-party rows have disabled update action.
    for (const unsupported of ['historic-340', 'dev-build', 'third-party']) {
      const row = screen.getByText(unsupported).closest('tr');
      if (!row) throw new Error(`${unsupported} row not found`);
      expect(within(row).queryByRole('button', { name: 'Update available' })).toBeNull();
      const btn = within(row).getByRole('button', {
        name: /Managed channel updates require panel v3\.4\.1\+/,
      }) as HTMLButtonElement;
      expect(btn.disabled).toBe(true);
    }

    const stableRow = screen.getByText('stable-behind').closest('tr');
    if (!stableRow) throw new Error('stable-behind row not found');
    fireEvent.click(within(stableRow).getByRole('button', { name: 'Update available' }));

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).queryByRole('radio')).toBeNull();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Update' }));
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    expect(post).toHaveBeenCalledWith(
      '/panel/api/nodes/updatePanel',
      { ids: [1], channel: 'preserve' },
      { headers: { 'Content-Type': 'application/json' } },
    );
  });

  it('filters bulk selection to eligible online enabled release nodes and sends channel="preserve"', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', {}));
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
      new Msg(true, '', [
        { id: 1, name: 'stable-behind', ok: true },
        { id: 2, name: 'stable-ahead', ok: true },
      ]),
    );

    renderWithProviders(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <NodesPage />
      </ConfigProvider>,
    );

    for (const name of [
      'stable-behind',
      'stable-ahead',
      'dev-build',
      'historic-340',
      'disabled-stable',
      'offline-stable',
    ]) {
      const row = screen.getByText(name).closest('tr');
      if (!row) throw new Error(`${name} row not found`);
      fireEvent.click(within(row).getByRole('checkbox'));
    }

    fireEvent.click(screen.getByRole('button', { name: /Update Selected/ }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Update' }));

    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    expect(post).toHaveBeenLastCalledWith(
      '/panel/api/nodes/updatePanel',
      { ids: [1, 2], channel: 'preserve' },
      { headers: { 'Content-Type': 'application/json' } },
    );
  });

  // A node refresh must not ask GitHub again; only a fresh lookup replaces the last answer.
  it('leaves the release lookup alone when the nodes are refreshed, and keeps its last answer', async () => {
    let answers = true;
    const get = vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) => {
      if (url !== '/panel/api/server/getPanelUpdateInfo?channel=stable')
        return new Msg(true, '', {});
      return answers
        ? new Msg(true, '', { channel: 'stable', latestVersion: 'v1.14.0' })
        : new Msg(false, 'unavailable', null);
    });
    const lookups = () =>
      get.mock.calls.filter(
        ([url]) => url === '/panel/api/server/getPanelUpdateInfo?channel=stable',
      ).length;
    const queryClient = makeTestQueryClient();
    renderWithProviders(<NodesPage />, { queryClient });
    const badges = () => screen.getAllByRole('button', { name: 'Update available' }).length;
    await waitFor(() => expect(badges()).toBe(1));
    expect(lookups()).toBe(1);

    answers = false;
    await act(() => queryClient.invalidateQueries({ queryKey: keys.nodes.root() }));
    expect(lookups()).toBe(1);

    await act(() => queryClient.invalidateQueries());
    expect(lookups()).toBe(2);
    expect(badges()).toBe(1);
  });
});
