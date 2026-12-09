# Dependency notice

This player embeds components of [go-librespot](https://github.com/devgianlu/go-librespot), pinned at `bd3fa7407eb1ab595295446e1be50cb9663e69cb`, licensed under GNU GPL version3. The upstream license is reproduced in `LICENSES/go-librespot-GPL-3.0.txt`. Review and satisfy applicable source/license obligations before distributing a combined executable. This notice does not relicense the separate MIT zarlmono/zkit project or claim an MIT-only license for the combined player.

The player also uses Charm libraries and the MIT-licensed zkit. Their source/module licenses remain with their respective authors. Native decoder/audio runtime libraries are dynamically linked on this build; this is not a dependency-free static executable.

The PulseAudio client is a locally patched copy of `github.com/jfreymuth/pulse v0.1.3`; its MIT license is retained at `../../../third_party/pulse/LICENSE`, with provenance and patch details in `../../../third_party/pulse/PATCHES.md`. Repository builds link this copy through the external dependency replacement in `go.mod`.
