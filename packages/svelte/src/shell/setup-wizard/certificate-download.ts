import type { SetupCertificates } from '../../data';

/**
 * Saves the authority the server made as a file. It comes in base64 inside
 * the answer, so a browser saves it without asking the server again.
 */
export const downloadAuthority = (
  made: SetupCertificates,
  filename: string,
): void => {
  const bytes = Uint8Array.from(atob(made.printer_authority), (c) =>
    c.charCodeAt(0),
  );
  const url = URL.createObjectURL(
    new Blob([bytes], { type: 'application/pkix-cert' }),
  );
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(url);
};
