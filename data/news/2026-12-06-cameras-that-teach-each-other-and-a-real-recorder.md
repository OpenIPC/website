---
title: Cameras that teach each other, and a recorder that does the job
date: 2026-12-06
summary: "A camera that is unsure of what it sees can now send that one frame to be labelled, so the next version of the model is trained on what the last one got wrong. OpenIPC's recorder became a full recorder — analogue and IP cameras side by side, on HiSilicon, Rockchip or a fanless x86 box — and we had to write our own neural-network compilers to get plate reading onto five more chip families."
author: OpenIPC team
---

## OpenIPC's recorder became a recorder

Last week vigil had just grown a screen. It now does the job: it records,
plays back, keeps events, raises alarms, backs up, and has both a web
interface and an on-screen one. Up to thirty-six cameras, in layouts up to
six by six. It picks the monitor's own mode from what the monitor says about
itself, and puts sound out over HDMI. It speaks Dahua's and Hikvision's
protocols as well as NETIP, so it can take in cameras that were never ours.

It also keeps what the cameras' AI found, and the way it does that is worth
a sentence: the recorder has no models of its own and runs no inference at
all. Each camera already carries a neural accelerator and already reads
plates and spots objects with it; vigil simply collects what they report. So
the detection never competes for the recorder's processor, it costs the
recorder nothing, and it scales with the number of cameras rather than with
the box in the cupboard. A recorder chip with no accelerator whatsoever
still gets a yard full of cameras that recognise what they see.

The part worth stopping on: it records analogue cameras and IP cameras side
by side. A hi3520dv200 board captures its analogue inputs, shows them in
their tiles and encodes them, with twenty-five different analogue decoder
chips recognised. A yard with four old coaxial cameras and two new network
ones is now one recorder's job.

It also stopped being tied to camera silicon. Besides HiSilicon it runs on
Rockchip boards and on the small fanless x86 boxes sold as mini routers and
set-top players — no graphics card in them, and none needed: the decoding
and the mosaic are done by the chip's own video blocks while the processor
only reads the headers. Four cameras at 1080p and above were checked that
way on a Celeron and on an i3. A stream the hardware cannot take is refused
rather than quietly handed to the processor. The core also builds for
Windows.

## The chips inside recorders got open drivers

Two weeks ago one recorder chip got open drivers, last week a second. This
week the kernel modules for eight more came up from their SDKs' sources: the
Hi3521A, Hi3521DV100, Hi3520DV300 and DV400, the Hi3531A, the Hi3535, the
Hi3536 V100 and the Hi3536CV100. Xiongmai's side
got open drivers for the XM8520D and XM8521DV200, and video output for the
XM8536E.

Their bootloaders came too, with a logo on HDMI or VGA so the box does not
sit black while it starts, and `ipctool` learnt to look at a recorder and
name the analogue video decoders soldered to it.

## We had to write the compilers ourselves

Here is the thing nobody advertises about a camera's "AI accelerator": the
chip can run a neural network, but the manufacturer gives you no way to turn
your network into something it will run. Two of those gaps are now filled
with our own tools — one compiler for Novatek's NT9856x engine, another that
takes an ONNX model to Xiongmai's V200 accelerator, the latter with a
bit-exact simulator so you can check on a workstation what the chip will do.

The pay-off arrived the same week. Plate reading and object detection, which
last week ran on one SigmaStar part, now run on five families: that
SigmaStar, HiSilicon's Hi3516CV6xx, Goke's GK7205V5x0, Xiongmai's XM530V200
and Novatek's NT9856x.

## Plate reading got more accurate

A camera used to read a plate and tell you. Now it collects several looks at
the same vehicle and combines them character by character, and it says how
it arrived at an answer — reads that agreed, or a plate it has seen before.
Reads it is not sure of are kept separately and stay out of the alarms. A
car parked in view is read again less and less often instead of every ten
seconds. If the best candidate in the frame reads badly, the camera tries
the next one. And the web interface will show you the last hour's vehicles,
with the pictures each read came from.

## The cameras have started teaching each other

Buy a camera with a closed firmware and its cleverness is fixed on the day
it shipped. The maker trained a model once, put it in the image, and that is
the model you will have in five years. Your camera meets the thing the model
gets wrong every night, and nobody ever hears about it.

This week the last piece of the other arrangement landed: the cameras' own
side of it. A camera that is unsure of
something — a plate it cannot quite read — keeps that one frame and sends
it. Stronger models on stronger machines work out what was actually in it.
The answer goes into the training set for the next version of the model, and
that version is published and shipped back out to every camera. Then the
cameras find what the *new* model gets wrong, and it goes round again.

Each turn of that loop is fed by the previous turn's failures, so the system
gets better at exactly the things it is worst at, and it gets better faster
the more cameras are turning it. People who work on large AI systems have a
name for a machine that improves itself from its own mistakes — recursive
self-improvement — and it is usually discussed in the context of enormous
models in data centres. Here it is cheap cameras on real walls,
looking at real yards in bad light — which happens to be exactly the
material no dataset contains. No vendor can match it by buying data, because the data
is the failures of the cameras already on the walls.

The arrangement is bounded deliberately, and it is worth knowing how. An
owner opts in and gets a code; each camera gets its own token; there is a
daily cap. Nobody reads what arrives: the samples are never served to
anyone, the project's own maintainers included, and the labelling is done by
the larger models. An owner can see how many frames each of their cameras
has sent, cut a camera off, or delete everything it ever sent in one go. And
the part the privacy page states plainly rather than burying: the frames are
not blurred, so other people's cars and other people are in them.

## Installing a Fullhan camera without soldering, experimentally

Installing on these boards meant reaching the bootloader's prompt, and
reaching it meant a serial port. [The guide](https://github.com/OpenIPC/wiki/blob/master/en/install-fullhan.md) now carries a
route that does not — marked experimental, because that is what it is.

Around it went the practical detail such a route needs: how to give Ctrl-C
enough time to stop the bootloader, what to do when it refuses to stop at
all, the stock telnet password for each firmware version, and how to keep
the camera's own MAC address and its factory block rather than losing them
on the way. If you already installed one the hard way and lost that block,
there are steps to put it back.

A Tuya F1602-D2 pan/tilt camera arrived alongside, with its sensor driven
from source and its Wi-Fi set up by showing it a QR code.

## Novatek's own applications now run on our drivers

For the NT98321, NT98323, NT98331 and NT98332, the vendor's media modules
have open replacements — the entity manager, the memory service, the
display, the encoders, capture, JPEG decoding, audio. The test that matters:
Novatek's own stock applications run on top of them.

## A pan/tilt head that knows where its ends are

Autofocus can now hunt blind when it has nothing to go on, choose between
several peaks instead of taking the first, and be triggered per axis. Heads
driven by an MS32006 stepper work, including its IR-cut filter, and a head
that counts its own steps can be calibrated: the web interface has a button
for it, hard and soft end-stops, an origin, and a map of presets and limits.

## Also

Thirty-eight repositories saw work this week, and 482 pull requests were
merged.

- **the wiki** also documented [plate reading in
  Russian](https://github.com/OpenIPC/wiki/blob/master/ru/majestic-lpr.md) — every chip that reads
  plates, what each one costs you and which is next — and the sure and
  unsure reads; added the Tuya F1602-D2 and a Dahua camera; explained CVBS
  output on the Hi3516CV300; and corrected how old firmware reaches the
  split package.
- **majestic** brought the NT9856x a long way besides its detector: the live
  picture, exposure, bitrate and regions of interest, corridor mode, PWM
  lamps and the pad map. Anyka's EV200 and EV300 got their codecs, day and
  night from the exposure, battery reporting, HLG and audio. Ingenic's T40
  and T41 report ISP metrics and switch day to night by themselves.
- **firmware** put whole media stacks behind the new recorder chips, shipped
  the plate and detection models for Novatek and Xiongmai, and added
  Rockchip RK3588 and RK3568 boards.
- **u-boot** added the Hi3536 V100, Hi3531A, XM8536D and XM8536E recorder
  chips and Rockchip NVR boards on mainline.
- **qemu-bench** built twins for a Reolink E340, a Wyze Window Cam and the
  Fullhan V200's ISP, and modelled the Hi3536's HDMI transmitter.
- **openxiongmai** also opened the V200's CNN work area and its sensor
  tunings; **opensigmastar** opened HDMI with audio and a 32-channel
  decoder; **openfullhan** brought the MIS4001 up from source.
- **defib** gained a recovery web interface with a wiring guide, and can now
  read SPI NAND boards and upload a dump over the network.
- **builder** added the Vstarcam C8622, an Escam, a Yeskamo, the XM IVG-N8S
  and a Xiongmai robot camera with a TFT; **coupler**, **motors**,
  **viewer**, **vectis**, **camex**, **nvr**, **devourer**, **waybeam**,
  **openingenic**, **ipctool**, **smolrtsp**, **python-dvr**, **aic8800**
  and **safari-hevc-qa** carried board, driver, tooling and player work.
- **website** made the catalogue answer from memory so a search takes
  milliseconds, added the Xiongmai V200 series, and gzipped what it serves.
