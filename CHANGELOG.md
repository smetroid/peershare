# Changelog

## [0.3.1](https://github.com/smetroid/peershare/compare/v0.3.0...v0.3.1) (2026-12-11)


### Bug Fixes

* harden share and mount, add tests, split into internal packages ([#14](https://github.com/smetroid/peershare/issues/14)) ([00f3067](https://github.com/smetroid/peershare/commit/00f3067b517538c3dec2b8db7dce0b115d253ada))

## [0.3.0](https://github.com/smetroid/peershare/compare/v0.2.1...v0.3.0) (2026-11-22)


### Features

* **relay:** add Helm chart and publish the image to ghcr ([#10](https://github.com/smetroid/peershare/issues/10)) ([da6bc8c](https://github.com/smetroid/peershare/commit/da6bc8c13502b13441bae39affc8716ad96394a5))


### Bug Fixes

* **deps:** Bump github.com/libp2p/go-libp2p from 0.51.0 to 0.52.0 ([#8](https://github.com/smetroid/peershare/issues/8)) ([4e91345](https://github.com/smetroid/peershare/commit/4e9134590a12843b45b3628cfa5e959bb65ade8d))

## [0.2.1](https://github.com/smetroid/peershare/compare/v0.2.0...v0.2.1) (2026-11-09)


### Bug Fixes

* **deps:** Bump github.com/libp2p/go-libp2p from 0.50.0 to 0.51.0 ([#6](https://github.com/smetroid/peershare/issues/6)) ([b9f5518](https://github.com/smetroid/peershare/commit/b9f5518533a49c2dad77bb8824fe27adfc6088fd))
* **deps:** Bump golang.org/x/net from 0.61.0 to 0.62.0 ([#7](https://github.com/smetroid/peershare/issues/7)) ([76323e9](https://github.com/smetroid/peershare/commit/76323e9f960a5e4d0bc37e64eaa95ff9d7ee4f00))
* **mount:** keep the ticket's addresses so streams can redial ([#4](https://github.com/smetroid/peershare/issues/4)) ([2ceb4a8](https://github.com/smetroid/peershare/commit/2ceb4a839df29fbe058cd128ccb618bf4aa32e57))

## [0.2.0](https://github.com/smetroid/peershare/compare/v0.1.0...v0.2.0) (2026-10-23)


### Features

* **share:** add -announce for Cloudflare Tunnel ([b56995b](https://github.com/smetroid/peershare/commit/b56995bb6a99b1e8575267fe32cd70e1b5ca0c96))

## 0.1.0 (2026-10-22)


### Features

* share a directory with peers by public key over libp2p ([edd1310](https://github.com/smetroid/peershare/commit/edd1310a51f42f9f9319c680120433fbafd9bf41))
