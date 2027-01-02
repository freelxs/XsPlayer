# Third-party licenses

XsPlayer itself is released under the MIT + NO CLAUDE License (MITNC-1.0).
The files below are separate works that keep their own licenses.

## libmpv (LGPL-2.1-or-later)

Desktop packages may include the official `-Dgpl=false` libmpv builds published
by [mygo-player](https://github.com/arixbit/mygo-player) at the `native-mpv`
release. Those builds are LGPL-2.1-or-later and are shipped as standalone,
replaceable dynamic libraries:

- macOS: `libmpv.dylib` (universal binary produced from the `darwin-arm64` and
  `darwin-amd64` builds)
- Windows: `mpv-2.dll` beside `XsPlayer.exe`
- Linux: `libmpv.so` beside the executable

SHA-256 values and download URLs come from mygo-player's
`internal/desktopmpv/mygo-plugin.json`. `scripts/fetch-libmpv.sh` verifies each
download before packaging. `mygo build` then installs those verified plugin
libraries into the desktop package; on macOS it lipos the arm64 and amd64
dylibs into one universal `libmpv.dylib`.

Corresponding source for these libmpv builds is available from the mygo-player
`native-mpv` release and from the upstream mpv / FFmpeg projects used to produce
the `-Dgpl=false` libraries.

You may replace the bundled library without rebuilding XsPlayer:

1. Set `MYGO_NATIVE_MPV` to the full path of another compatible libmpv dynamic
   library, or
2. Replace the packaged `libmpv.dylib`, `mpv-2.dll`, or `libmpv.so` with your
   own LGPL-compatible build of the same library name.

Docker and `--web` deployments do not download, bundle, or load libmpv. Browser
playback uses HTML5 video and hls.js only.

## Other components

- [MyGo](https://github.com/egoist/mygo) — see the MyGo project license
- [mygo-player](https://github.com/arixbit/mygo-player) — see the mygo-player project license
- [hls.js](https://github.com/video-dev/hls.js) — Apache-2.0 (`webassets/hls.min.js`)
- [Artplayer](https://github.com/zhw2590582/Artplayer) — MIT (`webassets/artplayer.js`)
- [anacrolix/torrent](https://github.com/anacrolix/torrent) — MPL-2.0. Used as a library for built-in magnet streaming. XsPlayer remains MITNC-1.0; this dependency keeps its own license.
