import { deviceThumbnailUrlOf } from '@prusa/connect-ui/data';

/**
 * The address of the picture inside a file on a printer. A size, such as a
 * print's record carries, names the file with its path, so the core shows no
 * picture of a file of another size there.
 */
export const printerThumbnailUrl = (
  client: Parameters<typeof deviceThumbnailUrlOf>[0],
  deviceId: string,
  path: string,
  size?: number,
): string =>
  deviceThumbnailUrlOf(
    client,
    deviceId,
    path,
    size === undefined ? undefined : { size },
  );

/** printerThumbnailUrl for one client, in the shape the app context takes. */
export const printerThumbnails =
  (client: Parameters<typeof deviceThumbnailUrlOf>[0]) =>
  (deviceId: string, path: string, size?: number): string =>
    printerThumbnailUrl(client, deviceId, path, size);
