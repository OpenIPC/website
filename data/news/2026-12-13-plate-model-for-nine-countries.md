---
title: A plate model for nine countries, and firmware updates through Home Assistant
date: 2026-12-13
summary: "lpr-world-v2 reads the plates of nine countries and was published for six neural accelerators in one week. A camera reports its updates to Home Assistant and flashes on a command from there. On cameras with two lenses each sensor became a camera of its own, and Novatek's recorder chips now run detection themselves."
author: OpenIPC team
---

## A plate model for nine countries

`lpr-world-v2` reads the plates of nine countries and reports which country a
plate belongs to. It was published for six neural accelerators in one week —
Rockchip, HiSilicon, SigmaStar, Novatek and two at Xiongmai. The model can be
kept on an SD card instead of in the firmware.

On Rockchip the accelerator was moved to its rated clock and the search for a
plate in the frame to 8-bit integers. Reading a plate takes a third of the
accelerator time. Object detection runs on the same accelerator.

## Firmware updates through Home Assistant

A camera reports an available update to Home Assistant and flashes on a
command from there. Cameras update one at a time. There is a nightly schedule
for fresh builds and a rollout script. The camera reports progress step by
step.

## The second sensor became a camera of its own

On cameras with two lenses each sensor is now a separate camera: `?camera=1`
and `?camera=2`, its own NETIP channel, its own ONVIF profile, mirror and
flip applied separately.

On the Xiongmai V200 the two lenses are stitched into a wide picture served
as camera 0, and both lenses stay available separately. All the streams run
at once, within a budget worked out for the board. There is one microphone on
the board and both cameras hear it.

## Detection on Novatek recorders

The NA51103 and NT98332 run YOLOv8n on their own accelerator: the recorder
finds people, vehicles and animals itself, across sixty-four decoded
channels. Cameras without an accelerator, analogue ones included, no longer
have to compute. vigil's support for these chips is marked experimental.

The same chips gained RAID.

## vigil's web interface follows its screen

Settings, alarms, channel tools, backup, the AI pages, live and playback
controls, storage, network and system in the browser now use the on-screen
layout. Playback shows up to four cameras, the pages fit a phone screen, and
two-finger zoom works. The on-screen interface displays Latin, Cyrillic and
Chinese.

## Novatek's open drivers on real chips

An open HDAL library was added. The chip's neural engine runs the project's
networks on hardware, and the second compute engine was measured on an
NT98332. The encoder, the decoder and the display output work on silicon.
Builds target 64-bit ARM, with 32-bit callers kept.

## The doorbell button as an ONVIF event

The doorbell button has its own `doorbell.*` settings. A press goes out as an
ONVIF digital-input event, which a recorder or a home system subscribes to.
The web interface has a section for it and the wiki [a
page](https://github.com/OpenIPC/wiki/blob/master/en/howto-doorbell-from-camera.md).

## Plate reading in nvr

nvr is the recorder for an ordinary server; its neural networks run on the
host.

Plates with a three-digit region code were read without their last character.
A shortened plate passes the format check — eight characters is also a legal
length for a Russian plate — so a wrong number reached the event with nothing
to mark it as wrong. A second reading engine was added: it knows how the
plates of Russian and Kazakh regions are built, and takes its next candidate
by confidence when the format is broken.

Confirmation across frames was rewritten: a full and a shortened read of one
car fall into the same group, and the event takes the group's best read.

The event describes the vehicle: make and model, body type, colour, which way
it faces, approximate model year. The plate itself is unaffected.

## Also

Forty-one repositories saw work this week: 480 pull requests were merged, and
the rest arrived as direct commits.

- **the wiki** documented the nine-country model in
  [English](https://github.com/OpenIPC/wiki/blob/master/en/majestic-lpr.md) and
  [Russian](https://github.com/OpenIPC/wiki/blob/master/ru/majestic-lpr.md), the [Home Assistant
  firmware updates](https://github.com/OpenIPC/wiki/blob/master/en/majestic-mqtt.md), the doorbell
  button, `?camera=N`, [growing SigmaStar's media
  heap](https://github.com/OpenIPC/wiki/blob/master/en/memory-tuning.md), and which settings have
  been removed.
- **linux** took a hundred and five changes: Novatek display, capture and
  clocks, and the split NOR layout on Rockchip's RV1106.
- **majestic** gave Novatek sliders that show sharpness and noise reduction
  while dragging, motion detection on the chip's own engine, and a microphone
  on an external I2S codec. Fullhan gained a Live page, MJPEG, metering and
  slow shutter. Rockchip's RV1126 keeps its picture when a stream restarts.
- **nvr** publishes events over MQTT in Frigate's format, gained an endpoint
  for external AI agents and voice announcements in four languages.
- **defib** checks the echo of every command it types, keeps only confirmed
  chunks and resends Ctrl-C until U-Boot answers; an install path for the
  Hi3519DV500 on NAND was added.
- **openxiongmai** opened display, capture, audio and JPEG on the XM8536D and
  XM8536E; the V200 accelerator takes networks of up to 256 layers.
- **builder** added sixteen Xiongmai V200 boards, plus a Mercury, an Anjoy, a
  LookCam and a 4G board with pan and tilt; **coupler** added thirty-three
  boards that had no package.
- **majestic-af** focuses above a night noise floor, drives the Xiongmai
  V200's pan/tilt heads and reopens a port a getty has taken.
  **majestic-webui** added SoftAP settings with a QR code and shows each
  plate's country.
- **waybeam** dropped the scene detector, the attitude estimator, QR scanning
  and IMU support; the CV610 gained audio output through a speaker.
- **models** is a new repository holding the neural-network weights for nvr.
- **xmupdates** and **anjoyupdates** took in twenty-five Xiongmai firmware
  revisions and thirteen Anjoy builds.
- **website** gave news posts a social card, let the wizard install from an
  SD card, raised the limit on submitted samples and named the bootloader for
  eighteen more chips. **viewer**, **qemu-bench**, **u-boot**, **firmware**,
  **ipctool**, **openhisilicon**, **opensigmastar**, **sensors**,
  **microsnander**, **debrick**, **cerberus**, **divinus**, **devourer**,
  **smolrtsp**, **smolrtsp-libevent**, **onvif-tt**, **aviateur** and
  **atbm_60xx** carried platform, driver, tooling and player work.
