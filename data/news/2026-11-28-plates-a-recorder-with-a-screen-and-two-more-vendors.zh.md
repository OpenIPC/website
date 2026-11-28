---
title: "摄像机上直接读车牌、带屏幕的录像机，以及两家新的芯片厂商"
date: 2026-11-28
summary: "搭载 SigmaStar 芯片的摄像机可自行读取车牌，OpenIPC 自有的录像机新增了可用鼠标操作的屏幕界面，Rockchip 和 Grain Media 加入了受支持芯片名单，摄像机现在还能把画面输出到电视机，或向 Home Assistant 自报家门。"
author: "OpenIPC 团队"
---

## 摄像机自己读车牌

搭载 SigmaStar SSC378DE 的摄像机现在可以自己读取车牌：不需要服务器，不需要云，不需要订阅。它对真实车牌的完全正确率达到 97.6%——每个字符都对，而不是大致正确。目前支持的字符集是俄文和苏联时期车牌。

这带来的是一道能自己判断来者是谁的大门或院子。识别结果出现在你需要的地方：叠加绘制在画面上，或在网页界面中与来源照片并列列出。模型随 ultimate 固件一同发布，界面中有一个页面会告诉你摄像机需要什么才能做到这一点。

## OpenIPC 自有的录像机长出了屏幕

vigil 现在是一台不需要电脑就能使用的录像机：接上显示器和鼠标，它就有了自己的界面，设置就在上面。它保持每台已连接摄像机的两路码流，通过 RTSP、ONVIF 和 NETIP 提供服务，凭据加密存储，并且只录像到实际挂载的磁盘上——不会再写入虚空。

它运行在 SigmaStar 的 infinity2m 录像机芯片上，其中包括 SSR621Q，并且有一个适用于该板卡的固件镜像，支持硬盘、网络共享、USB Wi-Fi 和 4G modem。它的 bootloader 在启动过程中会在 HDMI 或 VGA 上绘制一个 logo。

## 再添两家芯片厂商：Rockchip 和 Grain Media

Rockchip 的 RV1103、RV1106、RV1103B、RV1109 和 RV1126——大量廉价摄像机所用的芯片——现在有了 OpenIPC 自有的 bootloader，同时支持 SPI NOR 和 SPI NAND，还有分离式闪存布局、带视频的模拟器机型和 CI 构建。

Grain Media 的 GM8126 在主线 Linux 7.3.6 上跑了起来，网络、闪存、SD 卡、I2C、采集和 H.264 编码器均可用，第一阶段引导是我们自己写的。它更老的 ISP328 得到了一个模拟器孪生体，镜头前还带场景，厂商固件转储现在能在孪生体中一路运行，从 boot ROM 直到 RTSP 视频。

Axera 的支持面也扩大了，新增 AX630C 和 Sipeed MaixCAM2 板卡，可从 eMMC 或 SD 卡启动。XiongMai 的 XM232 到场，带来了自己的内存例程、卡槽和开放模块。

## 检测不再只是日志里的一行

摄像机看到的现在能驱动它所做的：报警、补光灯以及对越线物体的计数都跟随移动。`objectDetect.visualize` 会勾勒出检测器报告的内容，每个类别一种颜色，叠加层旁的方框完整绘制且四角圆滑。计数线可以用任何文字命名。通过 NETIP，录像机可以询问摄像机有哪些检测器、开启它们，并接收它看到的每一个类别——从启动开始，而不是等到有事发生。无法运行的检测器会说明原因，而不是沉默。

它还变快了：开启优化构建推理引擎后，人员检测和仪表读数所需的时间减少了六分之一。

## 摄像机的画面上电视

摄像机现在可以把自身画面输出到显示器或电视上——通过 HDMI、复合视频，或 BT.1120 和 BT.656 数字接口，取决于芯片具备什么。HiSilicon 芯片率先支持，Hi3519DV500 在发现板上有 HDMI 桥接芯片应答时会启动输出。

## 摄像机向 Home Assistant 自报家门

把摄像机指向一个 MQTT broker，它就会向 Home Assistant 自我介绍，随后无需任何手工配置即可被列出。它的 `/metrics` 端点不需要登录，仪表盘想要的读数随取随用。

## OpenIPC 用自有 bootloader 安装到远为更多的摄像机上

一场漫长而不起眼的目录推进：Goke 的 GK7102 家族和 GK7206 家族、MStar 的 MSC313E、MSC316DC 和 MSC316DM、Hi3520DV200 和 Hi3536CV100、每一款 Ingenic 芯片、三款 Anyka 芯片以及 SigmaStar 的 Infinity6、6B0、6C 和 6E，现在都使用我们自己构建的 bootloader 和分离式闪存包安装。向导遵循每个 bootloader 实际支持的功能，而不是通用配方，并链接到你所用芯片的安装指南，而不是通用指南。

在 bootloader 本身中，全部十二个厂商家族都学会了同一条更新规则：如果压缩包里有 `firmware.bin` 就用它，否则分别使用内核和根文件系统。

## 无人机的视频链路学会了在丢包中幸存

waybeam 负责把飞行中摄像机的视频传出来，它现在可以随画面一起发送 Reed-Solomon 校验位，这样路上丢失一个数据报不会带走帧的一部分。它适用于 Star6E、Hi3516CV610 和 Maruko。

与之相伴的还有：CV610 上的低延迟模式，每个 slice 一编码完就立刻推出，每个包一个 H.265 slice；以及面向 goggles 所用 100 Hz 可变刷新率显示屏的 1080p、每秒 94 和 95 帧输出。

## 其他

本周有三十五个仓库有改动，合并了 407 个 pull request。

- **wiki** 新增了[视频输出](https://github.com/OpenIPC/wiki/blob/master/en/majestic-display.md)和[通过 MQTT 接入 Home Assistant](https://github.com/OpenIPC/wiki/blob/master/en/majestic-mqtt.md)的页面，撰写了 SSC378DE 上的车牌识别文档，记录了白光灯的开启和关闭端点以及适用于单驱动同时驱动两盏灯板卡的 `nightMode.whiteLightShared`，添加了 Asecam Vatilon PB1 和一台 Dahua 摄像机，将 SigmaStar 救砖指南切换到 microsnander，并解释了 gk7205v200 家族的内存布局。
- **majestic** 还把 Novatek 推进了一大步——带 HLG 画面的 HDR、宽幅传感器采集不再撕裂、麦克风不再低 40 dB、芯片温度计——给 SigmaStar 增加了按需整幅 4K 快照，并教会 Hi3519DV500 找到自己连接器上的传感器。
- **linux** 根据寄存器映射为五款 HiSilicon 芯片构建了 CRG 时钟驱动，让 Hi3536D V100 带着 SATA、USB 和 RTC 跑了起来，为两款录像机芯片添加了 V4L2 JPEG 编码器*和*解码器驱动，并加入了 GM8126 和 AX620U 时钟驱动。
- **u-boot** 发布了 SigmaStar 和 Hi3519DV500 的镜像，添加了 AK3918EV331 和 XM232，并从厂商 SDK 给 infinity2m 带来了内存参数。
- **qemu-bench** 添加了 Rockchip、Grain Media、XM232 和 PWM 机型，并在不做环境修改的情况下把一份 MStar 录像机转储启动到了控制台。
- **waybeam** 还把校验码在三个平台间共享；**devourer** 测量了繁忙空口时间并添加了 monitor 接收过滤器；**openxiongmai** 替换了四个泄漏的模块并驱动了 XM232。
- **majestic-webui** 构建了车牌页面，继续打磨 Live PTZ，并把所有页面默认改为 24 小时制，除非读者偏好 12 小时制；**cerberus** 可以从云端开启摄像机的移动检测器。
- **firmware** 在 XM530 和 XM550 上交付了人员检测器，在 SSC378DE 上交付了目标检测模型，新增了带斜杠零的新 OSD 字体，并让每个编码音频帧节省 9%。
- **ipctool**、**defib**、**coupler**、**builder**、**microsnander**、**camex**、**vectis**、**decoder**、**nvr**、**openhisilicon**、**openingenic**、**opennovatek**、**divinus**、**motors**、**sensors**、**viewer**、**aviateur**、**rnd-player**、**smolrtsp** 和 **python-dhip** 承载了板卡、驱动、工具和播放器方面的工作；**website** 重新部署了目录并打磨了向导。
