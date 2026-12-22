/**
 * The camera page's shell: what the web role fills in (service/internal/wall/page.go).
 *
 * /open-wall/camera/<token> is the address to share, and a link-preview bot
 * runs no script, so served from the wall's one shell every camera's preview
 * read the same (#681). The bundle builds this page once per language with
 * the camera left as the tokens below; the web role replaces them. The island
 * on it is the wall's own, and reads the address as it always has.
 *
 * Camera links only. A snapshot's address keeps /_shell/wall, which says
 * nothing about the camera: that page is what the wall's harvester fetches.
 *
 * The strings are a contract with page.go, which names them too; the build
 * test holds this side, the Go tests the other.
 */

/** The camera's public token, wherever the page names its own address. */
export const CAMERA_ID_TOKEN = 'openipc-shell-camera-id';

/** The camera's chip and sensor, "Hi3516EV300 + IMX335", in the title. */
export const CAMERA_HARDWARE_TOKEN = '__OPENIPC_CAMERA_HARDWARE__';

/** One camera's address, without a locale prefix. */
export const cameraPath = (token: string): string => `/open-wall/camera/${token}`;
