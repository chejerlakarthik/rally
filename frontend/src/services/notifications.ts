import { api, type PushTestResult } from './api';
import {
  onForegroundMessage,
  getNotificationPermission,
  isFirebaseConfigured
} from './firebase';

import { restorePushDevice, enablePushDevice, disablePushDevice, isPushDeviceDisabled } from './push-device';

export const notificationService = {
  // Check if push notifications are supported
  isPushSupported(): boolean {
    return (
      'Notification' in window &&
      'serviceWorker' in navigator &&
      isFirebaseConfigured()
    );
  },

  // Get current permission status
  getPermissionStatus(): NotificationPermission | 'unsupported' {
    return getNotificationPermission();
  },

  restorePushNotifications(userID: string): Promise<boolean> { return restorePushDevice(userID); },
  isDeviceDisabled(userID: string): boolean { return isPushDeviceDisabled(userID); },
  enablePushNotifications(userID: string): Promise<boolean> { return enablePushDevice(userID); },
  disablePushNotifications(userID: string): Promise<void> { return disablePushDevice(userID); },

  async sendTestPush(): Promise<PushTestResult> {
    return api.sendTestPush();
  },

  // Set up handler for foreground notifications
  setupForegroundHandler(
    onNotification: (title: string, body: string, data?: Record<string, string>) => void
  ): () => void {
    return onForegroundMessage((payload) => {
      onNotification(
        payload.title || 'Notification',
        payload.body || '',
        payload.data
      );
    });
  },
};
