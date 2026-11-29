---
title: Plates read on the camera, a recorder with a screen, and two more silicon vendors
date: 2026-11-28
summary: "A camera on a SigmaStar part reads number plates on its own, OpenIPC's own recorder grew an on-screen interface you drive with a mouse, Rockchip and Grain Media joined the list of supported silicon, and a camera can now put its picture on a television or announce itself to Home Assistant."
author: OpenIPC team
---

## The camera reads number plates by itself

A camera on a SigmaStar SSC378DE now reads number plates on its own: no
server, no cloud, no subscription. It gets 97.6% of real plates exactly
right — every character, not nearly right. The alphabet for now is Russian
and Soviet-era plates.

What that buys you is a gate or a yard that decides for itself who is at it.
The reads turn up where you need them: drawn onto the picture, or listed in
the web interface next to the photographs they came from. The models ship in
the ultimate firmware, and a page in the interface tells you what your
camera needs to do this.

## OpenIPC's own recorder grew a screen

vigil is now a recorder you can use without a computer: plug in a monitor
and a mouse and it has an interface of its own, with its settings on it. It
keeps both streams of each camera connected, serves them on RTSP, ONVIF and
NETIP, stores its credentials encrypted, and records only onto a disk that
is actually mounted — no more writing into nothing.

It runs on SigmaStar's infinity2m recorder chips, the SSR621Q among them,
and there is a firmware image for that board carrying disks, network
shares, USB Wi-Fi and 4G modems. Its bootloader draws a logo on HDMI or VGA
while the thing starts.

## Two more silicon vendors: Rockchip and Grain Media

Rockchip's RV1103, RV1106, RV1103B, RV1109 and RV1126 — the parts inside a
great many cheap cameras — now have OpenIPC's own bootloader for both SPI
NOR and SPI NAND, the split flash layout, emulator machines that carry
video, and builds in CI.

Grain Media's GM8126 came up on a mainline Linux 7.3.6 with its network,
flash, SD card, I2C, capture and H.264 encoder, on a first stage we wrote
ourselves. Its older ISP328 got an emulator twin complete with a scene in
front of the lens, and a vendor firmware dump now runs in the twin all the
way from the boot ROM to RTSP video.

Axera widened too, onto the AX630C and the Sipeed MaixCAM2 board, booting
from eMMC or an SD card. Xiongmai's XM232 arrived with its own memory
routine, card slot and open modules.

## Detection stopped being a line in a log

What the camera sees now drives what it does: an alarm, the lamp, and the
counting of things crossing a line all follow movement. `objectDetect.visualize`
outlines what the detector reports, a colour per class, with the boxes drawn
whole beside the overlay and their corners rounded. Counting lines can be
named in any alphabet. Over NETIP a recorder can ask which detectors a
camera has, switch them on, and receive every class it sees — from boot, not
only once something has happened. A detector that cannot run says why
instead of staying silent.

It also got faster: building the inference engine with optimisation on took
a sixth off the time person detection and meter reading need.

## The camera's picture on a television

A camera can now put its own picture out on a monitor or a TV — over HDMI,
over composite video, or over the BT.1120 and BT.656 digital interfaces,
depending on what the chip has. HiSilicon parts come first, and a
Hi3519DV500 brings the output up when it finds an HDMI bridge answering on
the board.

## The camera announces itself to Home Assistant

Point a camera at an MQTT broker and it introduces itself to Home
Assistant, which then lists it without anything being configured by hand.
Its `/metrics` endpoint asks for no login, so the readings a dashboard wants
are there for the asking.

## OpenIPC installs on far more cameras with its own bootloader

A long, unglamorous push through the catalogue: the Goke GK7102 family and
the GK7206 family, MStar's MSC313E, MSC316DC and MSC316DM, the Hi3520DV200
and Hi3536CV100, every Ingenic part, three Anyka parts and SigmaStar's
Infinity6, 6B0, 6C and 6E all now install using a bootloader we build
ourselves and the split flash package. The wizard follows what each
bootloader actually supports rather than a general recipe, and links the
installation guide for your chip instead of the generic one.

In the bootloader itself, every one of the twelve vendor families learnt the
same rule for updates: take `firmware.bin` if the archive has one, and
otherwise the kernel and root filesystem separately.

## The video link for drones learnt to survive a lost packet

waybeam, which carries video off a flying camera, can now send Reed-Solomon
parity alongside the picture, so a datagram lost on the way does not take a
piece of the frame with it. It works on Star6E, the Hi3516CV610 and Maruko.

Alongside it: a low-latency mode on the CV610 that pushes each slice out as
soon as it is encoded, one H.265 slice per packet, and 1080p at 94 and 95
frames a second for the 100 Hz variable-refresh displays goggles use.

## Also

Thirty-five repositories saw work this week, and 407 pull requests were
merged.

- **the wiki** gained pages for [video output](https://github.com/OpenIPC/wiki/blob/master/en/majestic-display.md)
  and for [Home Assistant over MQTT](https://github.com/OpenIPC/wiki/blob/master/en/majestic-mqtt.md), wrote up plate reading on the SSC378DE, documented the white lamp's
  on and off endpoints and `nightMode.whiteLightShared` for boards where one
  driver runs both lamps, added the Asecam Vatilon PB1 and a Dahua camera,
  switched the SigmaStar unbrick guide to microsnander, and explained the
  gk7205v200 family's memory layout.
- **majestic** also brought Novatek a long way — HDR with an HLG picture,
  a wide sensor captured without tearing, a microphone that is no longer
  40 dB down, the chip's temperature gauge — gave SigmaStar whole-4K
  snapshots on demand, and taught a Hi3519DV500 to find the sensors on its
  own connectors.
- **linux** built CRG clock drivers for five HiSilicon parts from their
  register maps, brought the Hi3536D V100 up with SATA, USB and an RTC,
  added V4L2 JPEG encoder *and* decoder drivers for the two recorder chips,
  and put the GM8126 and the AX620U clock driver in.
- **u-boot** published SigmaStar's and the Hi3519DV500's images, added the
  AK3918EV331 and XM232, and gave the infinity2m its memory arguments from
  the vendor SDK.
- **qemu-bench** added Rockchip, Grain Media, XM232 and PWM machines, and
  booted an MStar recorder dump to a console without an environment edit.
- **waybeam** also shared its parity code across three platforms;
  **devourer** measured busy airtime and added monitor receive filters;
  **openxiongmai** replaced four leaking modules and drove the XM232.
- **majestic-webui** built the plate pages, kept refining Live PTZ, and
  moved every page to a 24-hour clock unless the reader prefers 12;
  **cerberus** can switch a camera's motion detector on from the cloud.
- **firmware** shipped the person detector on XM530 and XM550, an object
  detection model on the SSC378DE, a new OSD font with a crossed zero, and
  9% off every encoded audio frame.
- **ipctool**, **defib**, **coupler**, **builder**, **microsnander**,
  **camex**, **vectis**, **decoder**, **nvr**, **openhisilicon**,
  **openingenic**, **opennovatek**, **divinus**, **motors**, **sensors**,
  **viewer**, **aviateur**, **rnd-player**, **smolrtsp** and **python-dhip**
  carried board, driver, tooling and player work; **website** re-staged the
  catalogue and sharpened its wizard.
