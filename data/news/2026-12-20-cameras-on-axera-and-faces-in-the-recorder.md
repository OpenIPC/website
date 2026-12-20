---
title: Cameras on Axera work now, and the recorder searches faces
date: 2026-12-20
summary: "majestic streams on the Axera AX620E and runs detection and plate reading on its NPU, which it could not do a month ago. Two OpenCV face models were built for Novatek's compute engine and vigil gained face search. SigmaStar's Mercury6 media stack now builds from source, and a SPI NAND chip in no table is read from its own ONFI page."
author: OpenIPC team
---

## Cameras on Axera work now

In November OpenIPC built firmware for Axera's chips, but majestic did not
stream on them: there was no backend. There is one now. On the AX620E, and on
the AX620Q and AX630C variants, majestic serves H.264 and H.265, takes
snapshots, draws overlays, and works with the AI-ISP, night mode and the
microphone. The sensor runs at the stream's rate, with slow shutter and QP
bounds, so low light comes out without the AI-ISP's smear. Picture profiles
can be written as text, and a stock tuning from another ISP version carries
over. Snapshots are also served as raw DNG.

The same chip's NPU runs object detection and plate reading beside the
AI-ISP. Motion is computed by the IVE block, on an IVPS output of its own.

Two repositories appeared. **openaxera** holds the SDK 3.0.0 sources: the
sensor libraries build without the vendor's build system, and the capture,
snapshot and audio samples build with OpenIPC's musl toolchain.
**axnpu-models** builds models with the Pulsar2 compiler: yolov8n and the
`lpr-world-v2` plate set, checked against FP32 in its simulator.

## Face recognition

Two OpenCV models were built for Novatek's compute engine: YuNet finds faces
and SFace matches them. On that basis vigil gained face search, on Novatek
for now, alongside search by picture.

## Analytics in vigil

The recorder reads plates itself on Novatek NA51103 chips: it looks for
vehicles on the sub-stream and asks the camera for one keyframe of the main
stream for the plate. Detection only runs when something has moved — the
sentry is the DEI block, which on these chips works as a motion detector, or
the camera's own alarms.

Analytics pages arrived: search, a heatmap, activity, a day summary and a
loitering detector. A camera's events are described as rows of a switch, a
schedule and actions; the actions include alarm outputs, FTP upload and
preset tours. The recorder's Mode changes the trade between the number of
channels, the picture size and analytics.

Recorders on the NT98321 were added: analogue capture, VGA, TV out,
detection. On speed and memory: stream parsing is faster, JPEG is computed
with integers, NEON blends were added, and the zero channel runs only while
it is watched.

## Fullhan finds people on a coprocessor

On the FH885xV200 the people detector runs on the ARC coprocessor through the
vendor's libhd_rpc. The model is taken from the file, and a held frame is
processed at 640x360.

## SigmaStar's Mercury6 opened

The media stack of SigmaStar's new generation builds from source: kernel
modules, user-space libraries, the ePTZ and MVE libraries, and the GC5623
sensor driver. Vendor bugs of severity one to three were fixed, along with
unloading and reloading the modules.

## An unknown flash chip no longer stops a boot

A SPI NAND part that is in no table is taken from a shared entry, or its
properties are read from the chip itself, out of its ONFI page. Done in
U-Boot and in the loaders for Axera, Novatek, Rockchip and Ingenic.

## Sound and overlays on Goke's GK710x

Audio works on the GK710x: the codec's ADC and DAC through libadi. Overlays
are drawn on the DSP's overlay areas, on both streams and on snapshots.
Night is decided from a photocell through the chip's ADC.

## Also

Thirty-one repositories saw work this week: 430 pull requests were merged,
and the rest arrived as direct commits.

- **the wiki** documented [the network install methods for
  Fullhan](https://github.com/OpenIPC/wiki/blob/master/en/install-fullhan.md), updating on
  Xiongmai's vendor U-Boot, the pins of a TP-Link Tapo C530WS whose IR-cut
  sits on a TMI8150B over SPI, and the new names of the boot images.
- **linux** took a hundred and sixty-three changes: the flash bus width from
  one setting across the mtd drivers, the split NOR layout on six more
  platforms, and a V4L2 motion detection driver for the Hi3520D V100.
- **majestic** also gave Ingenic sharpness, noise reduction, gain ceilings
  and gamma through the tuning file, Fullhan a smart GOP mode by default and
  black level by gain, and the Xiongmai V200 day and night from auto
  exposure. A renamed camera answers to its new name over mDNS without a
  restart, and Home Assistant shows the firmware build.
- **majestic-af** moved the description of the lens and the pan/tilt head out
  of files in `/etc` into `majestic.yaml`, lowers the coil current of a lens
  at rest, switches a motor off when its move ends, and focuses in one sweep
  on the MS41908.
- **opennovatek** opened TV out, VGA, capture and the AI engine on the
  NT98321, and fitted the DEI as a motion detector.
- **waybeam** learnt to record two streams at once and to put the second to
  sleep while nobody watches it, and gained a control socket with a JSON API.
- **vigil** also asks cameras for a keyframe instead of waiting for their
  GOP. **nvr** brought the archive and the cameras onto one scale with
  motion, shows a camera's time zone and hides RTSP passwords.
- **website** marked the recorder SoCs in the catalogue, listed every
  processor with a published bootloader, and moved NAND installs to
  `rootfs.ubifs`.
- Models and drivers: **nvtnpu-models**, **axnpu-models**, **opensigmastar**,
  **openxiongmai**, **openhisilicon**, **openingenic**, **openaxera** and
  **sensors**.
- Tools and boards: **ipctool**, **defib**, **coupler**, **builder** and
  **qemu-bench**.
- Firmware and applications: **u-boot**, **firmware**, **viewer**,
  **divinus**, **devourer**, **aviateur**, **majestic-webui**, **xmupdates**
  and **anjoyupdates**.
