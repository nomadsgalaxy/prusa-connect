import type { SessionEnd } from '../../data';

/**
 * Why a sign-in did not finish. The first five are what the server's callback
 * names in `sign_in_error` after a sign-in at the identity provider. `cookie`
 * is the page's own finding: the server accepted the sign-in and the browser
 * kept no session.
 */
export type SignInFailure =
  'provider' | 'id_token' | 'subject' | 'expired' | 'failed' | 'cookie';

export interface SignInScreenProps {
  /** The server this browser is signed in to, drawn under the title. */
  host?: string | undefined;
  /** The configured instance title, when the public settings provide it. */
  instanceName?: string | undefined;
  /** Why the sign-in is showing, which decides the sentence above the form. */
  ended?: SessionEnd | undefined;
  /** True while a sign-in is in flight. */
  busy?: boolean | undefined;
  /** Why the last sign-in at the identity provider did not finish. */
  failure?: SignInFailure | undefined;
  /** The last refusal, as it was thrown. Rendered through `describeFault`. */
  error?: unknown;
  /**
   * The identity provider this server signs people in through. When it is
   * set the screen offers one button that calls `onRedirect` and no password
   * form.
   */
  redirectProvider?: string | undefined;
  /**
   * The directory that checks the username and password, such as an LDAP
   * server. Set, the form says whose account to use.
   */
  directoryProvider?: string | undefined;
  onRedirect?: (() => void) | undefined;
  onSignIn: (username: string, password: string) => void;
}
