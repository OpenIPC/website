---
title: "Axera 上的摄像机现已可用，录像机可搜索人脸"
date: 2026-12-20
summary: "majestic 现在能在 Axera AX620E 上输出码流，并在其 NPU 上运行检测和车牌识别，而一个月前它还做不到。为 Novatek 的计算引擎构建了两个 OpenCV 人脸模型，vigil 增加了人脸搜索。SigmaStar 的 Mercury6 媒体栈现在可以从源码构建，不在任何表中的 SPI NAND 芯片可以从它自己的 ONFI 页读取。"
author: "OpenIPC 团队"
---

## Axera 上的摄像机现已可用

11 月 OpenIPC 为 Axera 的芯片构建了固件，但 majestic 无法在上面输出码流：没有后端。现在有了。在 AX620E 以及 AX620Q 和 AX630C 变体上，majestic 提供 H.264 和 H.265，拍摄快照，绘制叠加层，并支持 AI-ISP、夜间模式和麦克风。传感器按码流的帧率运行，带慢速快门和 QP 限制，因此低光画面不会出现 AI-ISP 的拖影。图像配置可以写成文本，来自另一个 ISP 版本的原厂调优可以直接沿用。快照也以 raw DNG 形式提供。

同一芯片的 NPU 在 AI-ISP 之外还运行目标检测和车牌识别。运动由 IVE 块在它自己的一路 IVPS 输出上计算。

新增了两个仓库。**openaxera** 包含 SDK 3.0.0 的源码：传感器库无需厂商的构建系统即可构建，采集、快照和音频示例用 OpenIPC 的 musl 工具链构建。**axnpu-models** 用 Pulsar2 编译器构建模型：yolov8n 和 `lpr-world-v2` 车牌模型集，并在其模拟器中对照 FP32 校验。

## 人脸识别

为 Novatek 的计算引擎构建了两个 OpenCV 模型：YuNet 负责查找人脸，SFace 负责比对。在此基础上，vigil 增加了人脸搜索，目前先在 Novatek 上，与以图搜图并存。

## vigil 中的分析

录像机在 Novatek NA51103 芯片上自行读取车牌：它在子码流上查找车辆，并向摄像机请求主码流的一个关键帧用于车牌识别。检测只在有物体移动时才运行——哨兵是 DEI 块（在这些芯片上充当运动检测器），或者摄像机自身的报警。

新增了分析页面：搜索、热力图、活动、每日摘要和徘徊检测器。摄像机的事件以行来描述，每行有开关、时间表和动作；动作包括报警输出、FTP 上传和预置位巡航。录像机的 Mode 改变通道数、画面大小和分析之间的权衡。

新增了 NT98321 上的录像机：模拟采集、VGA、TV out、检测。速度和内存方面：码流解析更快，JPEG 用整数计算，新增了 NEON 混合，零通道只在被观看时运行。

## Fullhan 在协处理器上检测人

在 FH885xV200 上，人体检测器通过厂商的 libhd_rpc 在 ARC 协处理器上运行。模型从文件中获取，暂存的一帧以 640x360 处理。

## SigmaStar 的 Mercury6 已开放

SigmaStar 新一代的媒体栈可从源码构建：内核模块、用户空间库、ePTZ 和 MVE 库，以及 GC5623 传感器驱动。修复了严重级别一到三的厂商 bug，以及模块卸载和重载的问题。

## 未知闪存芯片不再阻止启动

不在任何表中的 SPI NAND 器件取自一个共享条目，或者从芯片自身的 ONFI 页读取其属性。已在 U-Boot 以及 Axera、Novatek、Rockchip 和 Ingenic 的加载器中完成。

## Goke GK710x 上的声音和叠加层

GK710x 上音频能用了：编解码器的 ADC 和 DAC 通过 libadi 工作。叠加层绘制在 DSP 的叠加区域上，两个码流和快照上都有。夜间与否由光电元件通过芯片的 ADC 判断。

## 其他

本周 31 个仓库有改动：合并了 430 个 pull request，其余的以直接提交的形式到来。

- **wiki** 记录了 [Fullhan 的网络安装方法](https://github.com/OpenIPC/wiki/blob/master/en/install-fullhan.md)，更新了 Xiongmai 原厂 U-Boot、TP-Link Tapo C530WS（其红外滤光片通过 SPI 接在 TMI8150B 上）的引脚，以及启动镜像的新名称。
- **linux** 有 163 项更改：闪存总线宽度改为跨 mtd 驱动由一个设置决定，split NOR 布局又覆盖六个平台，以及 Hi3520D V100 的 V4L2 运动检测驱动。
- **majestic** 还通过调优文件为 Ingenic 提供了锐度、降噪、增益上限和 gamma，为 Fullhan 默认提供智能 GOP 模式和按增益的黑电平，XiongMai V200 则根据自动曝光判断白天与夜间。改名的摄像机无需重启即可通过 mDNS 响应新名称，Home Assistant 会显示固件构建版本。
- **majestic-af** 把镜头和云台的描述从 `/etc` 中的文件移到了 `majestic.yaml`，降低镜头静止时的线圈电流，动作结束时关闭电机，并在 MS41908 上一次扫动完成对焦。
- **opennovatek** 在 NT98321 上打通了 TV out、VGA、采集和 AI 引擎，并将 DEI 用作运动检测器。
- **waybeam** 学会了同时录制两个码流，并在无人观看时让第二个休眠，还增加了带 JSON API 的控制 socket。
- **vigil** 还会向摄像机请求关键帧，而不是等待它们的 GOP。**nvr** 把存档和摄像机放到同一个带运动的时间刻度上，显示摄像机的时区，并隐藏 RTSP 密码。
- **website** 在目录中标注了录像机 SoC，列出了每款有已发布引导加载程序的处理器，并把 NAND 安装迁移到 `rootfs.ubifs`。
- 模型和驱动：**nvtnpu-models**、**axnpu-models**、**opensigmastar**、**openxiongmai**、**openhisilicon**、**openingenic**、**openaxera** 和 **sensors**。
- 工具和板卡：**ipctool**、**defib**、**coupler**、**builder** 和 **qemu-bench**。
- 固件和应用程序：**u-boot**、**firmware**、**viewer**、**divinus**、**devourer**、**aviateur**、**majestic-webui**、**xmupdates** 和 **anjoyupdates**。
