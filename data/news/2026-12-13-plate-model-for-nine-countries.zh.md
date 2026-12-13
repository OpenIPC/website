---
title: "覆盖九个国家的车牌模型，以及通过 Home Assistant 更新固件"
date: 2026-12-13
summary: "lpr-world-v2 可读取九个国家的车牌，并在一周内为六个神经加速器发布。摄像机向 Home Assistant 报告可用更新，并按其指令刷写固件。在双镜头摄像机上，每个传感器都成为独立的摄像机，Novatek 的录像芯片现在可自行运行检测。"
author: "OpenIPC 团队"
---

## 覆盖九个国家的车牌模型

`lpr-world-v2` 可读取九个国家的车牌并报告车牌所属的国家。它在一周内为六个神经加速器发布——Rockchip、HiSilicon、SigmaStar、Novatek，以及 Xiongmai 的两个。模型可以放在 SD 卡上，而不必放进固件。

在 Rockchip 上，加速器被调到额定时钟，帧内车牌搜索改用 8 位整数。读取一块车牌占用加速器三分之一的时间。目标检测运行在同一个加速器上。

## 通过 Home Assistant 更新固件

摄像机向 Home Assistant 报告可用更新，并按其指令刷写。摄像机逐台更新。有针对新构建版本的每夜计划任务和发布脚本。摄像机逐步报告进度。

## 第二个传感器成为独立的摄像机

在双镜头摄像机上，每个传感器现在都是独立的摄像机：`?camera=1` 和 `?camera=2`，各自的 NETIP 通道、各自的 ONVIF 配置文件，镜像和翻转分别生效。

在 Xiongmai V200 上，两个镜头拼接成一幅宽画面并作为 camera 0 提供，两个镜头仍可单独使用。所有码流同时运行，控制在为该板卡算出的预算之内。板卡上有一个麦克风，两个摄像机都能听到它。

## Novatek 录像机上的检测

NA51103 和 NT98332 在自带的加速器上运行 YOLOv8n：录像机在六十四个解码通道上自行发现人员、车辆和动物。没有加速器的摄像机（包括模拟摄像机）不再需要自己计算。vigil 对这些芯片的支持标记为实验性。

同样的芯片还获得了 RAID。

## vigil 的网页界面适配屏幕

浏览器中的设置、报警、通道工具、备份、AI 页面、实时与回放控制、存储、网络和系统现在都采用屏幕布局。回放最多显示四个摄像机，页面适配手机屏幕，支持双指缩放。屏幕界面可显示拉丁字母、西里尔字母和中文。

## 真实芯片上的 Novatek 开放驱动

新增了开放的 HDAL 库。芯片的神经网络引擎在硬件上运行本项目的网络，第二个计算引擎已在 NT98332 上实测。编码器、解码器和显示输出都能在硅片上工作。构建版本面向 64 位 ARM，同时保留 32 位调用方。

## 门铃按钮作为 ONVIF 事件

门铃按钮有自己的 `doorbell.*` 设置。按下按钮会作为 ONVIF 数字输入事件发出，录像机或家庭系统可订阅该事件。网页界面为它增加了板块，wiki 增加了[一个页面](https://github.com/OpenIPC/wiki/blob/master/en/howto-doorbell-from-camera.md)。

## nvr 中的车牌读取

nvr 是面向普通服务器的录像机；它的神经网络在主机上运行。

带三位地区代码的车牌读出来时缺少最后一个字符。缩短后的车牌能通过格式检查——八个字符也是俄罗斯车牌的合法长度——于是错误的号码进入了事件，没有任何标记表明它是错的。新增了第二个读取引擎：它了解俄罗斯和哈萨克斯坦地区车牌的构成方式，在格式不符时按置信度取下一个候选。

跨帧确认已重写：同一辆车的完整读取和缩短读取归入同一组，事件取该组的最佳读取。

事件描述车辆：品牌和型号、车身类型、颜色、朝向、大致的车型年份。车牌本身不受影响。

## 其他

本周有四十一个仓库出现改动：合并了 480 个拉取请求，其余以直接提交的形式到来。

- **wiki** 记录了九国模型的[英文](https://github.com/OpenIPC/wiki/blob/master/en/majestic-lpr.md)和[俄文](https://github.com/OpenIPC/wiki/blob/master/ru/majestic-lpr.md)版本、[Home Assistant 固件更新](https://github.com/OpenIPC/wiki/blob/master/en/majestic-mqtt.md)、门铃按钮、`?camera=N`、[增大 SigmaStar 的媒体堆](https://github.com/OpenIPC/wiki/blob/master/en/memory-tuning.md)，以及哪些设置已被移除。
- **linux** 纳入了一百零五项改动：Novatek 的显示、采集和时钟，以及 Rockchip RV1106 上的分离式 NOR 布局。
- **majestic** 为 Novatek 提供了拖动时实时显示锐度和降噪效果的滑块、芯片自带引擎上的移动侦测，以及外接 I2S 编解码器上的麦克风。Fullhan 获得了 Live 页面、MJPEG、测光和慢速快门。Rockchip 的 RV1126 在码流重启时保持画面。
- **nvr** 以 Frigate 的格式通过 MQTT 发布事件，新增了供外部 AI 代理使用的端点和四种语言的语音播报。
- **defib** 检查它输入的每条命令的回显，只保留已确认的块，并重发 Ctrl-C 直到 U-Boot 应答；新增了 Hi3519DV500 在 NAND 上的安装路径。
- **openxiongmai** 在 XM8536D 和 XM8536E 上开放了显示、采集、音频和 JPEG；V200 加速器可运行最多 256 层的网络。
- **builder** 新增了十六块 Xiongmai V200 板卡，外加一块 Mercury、一块 Anjoy、一块 LookCam 和一块带云台的 4G 板卡；**coupler** 新增了三十三块此前没有软件包的板卡。
- **majestic-af** 在夜间噪底之上对焦，驱动 Xiongmai V200 的云台，并重新打开被 getty 占用的端口。**majestic-webui** 新增了带二维码的 SoftAP 设置，并显示每块车牌所属的国家。
- **waybeam** 移除了场景检测器、姿态估计器、二维码扫描和 IMU 支持；CV610 获得了通过扬声器的音频输出。
- **models** 是一个新仓库，存放 nvr 的神经网络权重。
- **xmupdates** 和 **anjoyupdates** 收录了二十五个 Xiongmai 固件修订版本和十三个 Anjoy 构建版本。
- **website** 为新闻帖子添加了社交卡片，允许向导从 SD 卡安装，提高了提交样本的上限，并为另外十八款芯片标明了引导加载程序。**viewer**、**qemu-bench**、**u-boot**、**firmware**、**ipctool**、**openhisilicon**、**opensigmastar**、**sensors**、**microsnander**、**debrick**、**cerberus**、**divinus**、**devourer**、**smolrtsp**、**smolrtsp-libevent**、**onvif-tt**、**aviateur** 和 **atbm_60xx** 承载了平台、驱动、工具和播放器方面的工作。
