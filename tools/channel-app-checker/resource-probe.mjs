// Runs inside the sandbox, against either the Dev Host or the Go gateway.
export async function probeAssets(base) {
  const font = await new FontFace('ChannelAppProbe', `url(${base}probe.ttf)`).load()
  document.fonts.add(font)
  const response = await fetch(base + 'pixel.png', { credentials: 'omit' })
  if (!response.ok) throw Error('texture HTTP ' + response.status)
  const bitmap = await createImageBitmap(await response.blob())
  const gl = document.createElement('canvas').getContext('webgl2')
  if (!gl) throw Error('WebGL2 unavailable')
  const texture = gl.createTexture(), fb = gl.createFramebuffer()
  gl.bindTexture(gl.TEXTURE_2D, texture)
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, bitmap)
  gl.bindFramebuffer(gl.FRAMEBUFFER, fb)
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0)
  const pixel = new Uint8Array(4)
  gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, pixel)
  gl.deleteFramebuffer(fb); gl.deleteTexture(texture); bitmap.close()
  return [font.status, gl.getError(), ...pixel]
}
