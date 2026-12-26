import { fireEvent, screen } from '@testing-library/react';
import { Modal } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';

import PanelUpdateModal from '@/pages/index/PanelUpdateModal';
import { HttpUtil } from '@/utils';
import { renderWithProviders } from './test-utils';

let restoreUseModal = () => {};

describe('panel update modal', () => {
  afterEach(() => {
    restoreUseModal();
    restoreUseModal = () => {};
    vi.mocked(HttpUtil.post).mockReset();
    vi.mocked(HttpUtil.get).mockReset();
  });

  function mockModalConfirm() {
    const confirm = vi.fn();
    const useModal = vi.spyOn(Modal, 'useModal').mockReturnValue([
      {
        confirm,
        error: vi.fn(),
        warning: vi.fn(),
      } as unknown as ReturnType<typeof Modal.useModal>[0],
      <span key="modal-context" />,
    ]);
    restoreUseModal = () => useModal.mockRestore();
    return confirm;
  }

  it('lets the confirmation close before the update request finishes when dockerImage is omitted', () => {
    const confirm = mockModalConfirm();
    vi.mocked(HttpUtil.post).mockReturnValue(new Promise(() => {}));
    const onClose = vi.fn();
    const onBusy = vi.fn();
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          channel: 'stable',
          currentVersion: '1.5.0',
          latestVersion: 'v1.6.0',
          updateAvailable: true,
        }}
        onClose={onClose}
        onBusy={onBusy}
      />,
    );

    expect(
      screen.getByText(
        'This will update 3X-UI itself to the latest release and restart the panel service.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/cannot update itself in place/i)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Update Panel/ }));
    expect(confirm).toHaveBeenCalledOnce();
    const config = confirm.mock.calls[0]?.[0];
    if (!config?.onOk) throw new Error('Confirmation onOk handler was not registered');

    expect(config.onOk()).toBeUndefined();
    expect(onClose).toHaveBeenCalledOnce();
    expect(HttpUtil.post).toHaveBeenCalledWith('/panel/api/server/updatePanel');
    expect(onBusy).toHaveBeenCalledWith({
      busy: true,
      tip: 'Installation is in progress, please do not refresh this page (v1.6.0)',
    });
  });

  it('offers no dev channel and keeps normal update flow enabled on Linux hosts', () => {
    const confirm = mockModalConfirm();
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          channel: 'stable',
          currentVersion: '1.5.0',
          latestVersion: 'v1.6.0',
          updateAvailable: true,
          dockerImage: false,
        }}
        onClose={vi.fn()}
        onBusy={vi.fn()}
      />,
    );
    expect(screen.queryByRole('switch')).toBeNull();
    expect(screen.queryByText('Dev channel')).toBeNull();
    expect(
      screen.getByText(
        'This will update still-ui itself to the latest release and restart the panel service.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/cannot update itself in place/i)).toBeNull();

    const button = screen.getByRole('button', { name: /Update Panel/ }) as HTMLButtonElement;
    expect(button.disabled).toBe(false);
    fireEvent.click(button);
    expect(confirm).toHaveBeenCalledOnce();
  });

  it.each([
    {
      name: 'Docker image with stable update available',
      info: {
        channel: 'stable',
        currentVersion: '1.5.0',
        latestVersion: 'v1.6.0',
        updateAvailable: true,
        dockerImage: true,
      },
      expectedTags: ['v1.5.0', 'v1.6.0'],
    },
    {
      name: 'Docker image already up to date',
      info: {
        channel: 'stable',
        currentVersion: '1.6.0',
        latestVersion: 'v1.6.0',
        updateAvailable: false,
        dockerImage: true,
      },
      expectedTags: ['v1.6.0'],
    },
  ])(
    'disables in-place update with persistent guidance for $name',
    ({ info, expectedTags }) => {
      const confirm = mockModalConfirm();
      const onClose = vi.fn();
      const onBusy = vi.fn();
      renderWithProviders(
        <PanelUpdateModal open info={info} onClose={onClose} onBusy={onBusy} />,
      );

      expect(
        screen.getByText(/This panel runs from a Docker image and cannot update itself in place\./),
      ).toBeTruthy();
      expect(
        screen.getByText(
          /Pull your configured image and tag and recreate the container on the host/,
        ),
      ).toBeTruthy();
      expect(
        screen.getByText(/update your source checkout and rebuild for build-based Compose/),
      ).toBeTruthy();
      expect(
        screen.queryByText(
          'This will update still-ui itself to the latest release and restart the panel service.',
        ),
      ).toBeNull();

      for (const tag of expectedTags) {
        expect(screen.getByText(tag)).toBeTruthy();
      }

      const button = screen.getByRole('button', { name: /Update Panel/ }) as HTMLButtonElement;
      expect(button.disabled).toBe(true);
      fireEvent.click(button);
      expect(confirm).not.toHaveBeenCalled();
      expect(onClose).not.toHaveBeenCalled();
      expect(onBusy).not.toHaveBeenCalled();
      expect(HttpUtil.post).not.toHaveBeenCalled();
      expect(HttpUtil.get).not.toHaveBeenCalled();
    },
  );
});
