// canRender3D reports whether this browser can draw the 3D status map: a
// WebGL 2 context on a hardware renderer. A software renderer (SwiftShader,
// llvmpipe and the like, in VMs and remote desktops) counts as none: it would
// run the fan, not the map (docs/superpowers/specs/2026-12-23-status-map-3d-design.md).
const SOFTWARE = /swiftshader|llvmpipe|software|basic render/i;

export function canRender3D(): boolean {
  let gl: WebGL2RenderingContext | null = null;
  try {
    gl = document.createElement("canvas").getContext("webgl2");
  } catch {
    return false;
  }
  if (!gl) return false;
  const info = gl.getExtension("WEBGL_debug_renderer_info");
  const renderer = info ? String(gl.getParameter(info.UNMASKED_RENDERER_WEBGL)) : "";
  gl.getExtension("WEBGL_lose_context")?.loseContext();
  return !SOFTWARE.test(renderer);
}
