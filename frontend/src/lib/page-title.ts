// The browser tab's title: the page the person is on, then the server's name.
// The page part is read when the title is derived, so it follows the language
// and the names the stores hold. A name a store does not hold (not loaded yet,
// or an id it never had) leaves the page's generic label, never a blank.
import type { RouteParams } from '@prusa/connect-ui/router';
import { t as core, translateFor } from '@prusa/connect-ui/i18n';

import { dashboardIdOf } from './dashboard-id';
import { APP_NAMESPACE } from './i18n';
import { type AppPath, PATHS } from './routes';

const t = translateFor(APP_NAMESPACE);

/** Where the title reads the names of the things an address points at. */
export interface TitleNames {
  printer(id: string): string | undefined;
  person(id: string): string | undefined;
  dashboard(id: number): string | undefined;
  /** The module's title, for the extension's own page. */
  module(namespace: string): string | undefined;
  /** The title a module announced for one of its pages. */
  modulePage(namespace: string, path: string): string | undefined;
  /** The storage's display name. */
  storage(id: string): string | undefined;
  /** Whether a screen answers the pattern in this build. */
  answers(pattern: string): boolean;
  /** Whether the server keeps dashboards. */
  dashboardsOn(): boolean;
  /** Whether the diagnostics screen is on. */
  diagnosticsOn(): boolean;
  /** Whether the server's updates and backups screens are on. */
  upgradesOn(): boolean;
  /** Whether the home page draws the dashboard in place. */
  homeOnDashboard(): boolean;
  /** The id of the dashboard the home page draws, once it is known. */
  homeDashboard(): number | undefined;
  /** Whether the person has no saved dashboard, so the fleet one is drawn. */
  fleetHome(): boolean;
}

type Row = (params: RouteParams, names: TitleNames) => string | undefined;

const filled = (value: string | undefined): string | undefined =>
  value === undefined || value === '' ? undefined : value;

// The last segment that holds something, so a folder address with a trailing
// slash still names the folder.
const lastSegment = (path: string | undefined): string | undefined =>
  filled(
    path
      ?.split('/')
      .filter((part) => part !== '')
      .at(-1),
  );

const fixed =
  (key: string): Row =>
  () =>
    t(key);

const server =
  (tab: string): Row =>
  () =>
    core(`settingsServer.tab.${tab}`);

const redirect: Row = () => undefined;

const notFound = (): string => t('app.title.notFound');

// The dashboard screens draw the not-found screen when the server keeps no
// dashboards, and for an id that is not one.
const dashboardsPage: Row = (params, names) =>
  !names.dashboardsOn() || Number.isNaN(dashboardIdOf(params.id))
    ? notFound()
    : undefined;

const dashboardsLabel = (): string => t('app.nav.dashboards');

// The dashboard the home page and `/dashboards` both draw.
const homeDashboardTitle = (names: TitleNames): string => {
  if (names.fleetHome()) return core('dashboard.fleet.name');
  const id = names.homeDashboard();

  return (
    (id === undefined ? undefined : filled(names.dashboard(id))) ??
    dashboardsLabel()
  );
};

// With the dashboard as home, `/` draws it in place and goes nowhere.
const home: Row = (_params, names) =>
  names.homeOnDashboard() ? homeDashboardTitle(names) : undefined;

// The diagnostics screen and the server's updates and backups screens draw
// the not-found screen when their setting is off.
const unless =
  (on: (names: TitleNames) => boolean, row: Row): Row =>
  (params, names) =>
    on(names) ? row(params, names) : notFound();

const printerPage: Row = (params, names) =>
  filled(names.printer(params.id ?? '')) ?? t('app.title.printer');

const extensionPage: Row = (params, names) =>
  filled(names.module(params.namespace ?? '')) ??
  t('app.nav.settings.extensions');

// A path added to `PATHS` without a row here fails the type check.
const TITLES: Record<AppPath, Row> = {
  [PATHS.home]: home,
  [PATHS.dashboards]: (params, names) =>
    dashboardsPage(params, names) ?? homeDashboardTitle(names),
  [PATHS.dashboard]: (params, names) =>
    dashboardsPage(params, names) ??
    filled(names.dashboard(Number(params.id))) ??
    dashboardsLabel(),
  [PATHS.printers]: fixed('app.nav.printers'),
  [PATHS.printersAdd]: fixed('app.title.addPrinter'),
  [PATHS.printerDetail]: printerPage,
  [PATHS.printerDetailTab]: printerPage,
  [PATHS.jobs]: fixed('app.nav.jobs'),
  [PATHS.printerJobs]: (params, names) => {
    const printer = filled(names.printer(params.id ?? ''));

    return printer === undefined
      ? t('app.nav.jobs')
      : t('app.title.printerJobs', { printer });
  },
  [PATHS.jobDetail]: fixed('app.title.job'),
  [PATHS.storage]: fixed('app.nav.storage'),
  [PATHS.storageOldFile]: redirect,
  [PATHS.storageRoot]: (params, names) =>
    filled(names.storage(params.storage ?? '')) ?? t('app.nav.storage'),
  [PATHS.storageFolder]: (params) =>
    lastSegment(params.path) ?? t('app.nav.storage'),
  [PATHS.storageFile]: (params) =>
    lastSegment(params.path) ?? t('app.nav.storage'),
  [PATHS.tags]: fixed('app.nav.tags'),
  [PATHS.fractal]: fixed('app.nav.fractal'),
  [PATHS.fractalAccept]: fixed('app.fractal.network.wizard.accept.title'),
  [PATHS.fractalJoin]: fixed('app.fractal.network.wizard.join.title'),
  [PATHS.settings]: fixed('app.nav.settings.account'),
  [PATHS.settingsAccount]: fixed('app.nav.settings.account'),
  [PATHS.settingsAppearance]: fixed('app.nav.settings.appearance'),
  [PATHS.settingsExtensions]: fixed('app.nav.settings.extensions'),
  [PATHS.extensionDetail]: extensionPage,
  [PATHS.extensionDetailTab]: extensionPage,
  [PATHS.settingsDiagnostics]: unless(
    (names) => names.diagnosticsOn(),
    fixed('app.nav.settings.diagnostics'),
  ),
  [PATHS.settingsOldNetwork]: redirect,
  [PATHS.settingsServer]: redirect,
  [PATHS.settingsServerOverview]: server('overview'),
  [PATHS.settingsServerHealth]: server('health'),
  [PATHS.settingsServerUpdates]: unless(
    (names) => names.upgradesOn(),
    server('updates'),
  ),
  [PATHS.settingsServerBackups]: unless(
    (names) => names.upgradesOn(),
    server('backups'),
  ),
  [PATHS.settingsServerNetwork]: server('network'),
  [PATHS.settingsMaintenance]: redirect,
  [PATHS.settingsTokens]: fixed('app.nav.settings.tokens'),
  [PATHS.pair]: fixed('app.title.pair'),
  [PATHS.settingsPeople]: fixed('app.nav.settings.people'),
  [PATHS.settingsPrinterGroups]: fixed('app.nav.settings.printerGroups'),
  [PATHS.printerGroup]: fixed('app.nav.settings.printerGroups'),
  [PATHS.personAccess]: (params, names) =>
    filled(names.person(params.id ?? '')) ?? t('app.title.person'),
  [PATHS.settingsOldPeople]: redirect,
  [PATHS.modulePage]: (params, names) =>
    filled(names.modulePage(params.namespace ?? '', params.path ?? '')) ??
    t('app.nav.extensions'),
};

const known = (pattern: string): pattern is AppPath =>
  Object.hasOwn(TITLES, pattern);

/**
 * The page part of the tab title, or undefined for a page with no title of
 * its own because it sends the person on to another.
 */
export const pageTitle = (
  pattern: string | undefined,
  params: RouteParams,
  names: TitleNames,
): string | undefined =>
  pattern !== undefined && known(pattern) && names.answers(pattern)
    ? TITLES[pattern](params, names)
    : notFound();

/** `<page> – <server>`, or the server's name alone. */
export const documentTitle = (
  page: string | undefined,
  server: string,
): string =>
  page === undefined || page === '' ? server : `${page} – ${server}`;
