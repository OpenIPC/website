"""Build the vatilon snapshot: Vatilon's IP camera boards and cloud modules.

  python3 tools/board-donors/vatilon.py ~/reports/boards-catalogue/donors/raw/vatilon
  docker run --rm -v ~/reports/boards-catalogue/donors:/w -v $PWD/tools/board-donors:/t \\
    board-render:1 python3 /t/vatilon_snapshot.py /w/raw/vatilon /w/snapshots/vatilon-snapshot.tar

Runs in board-render:1 (Pillow). It reads only the capture. A page has the
board's photos (the sensor's side first, then the back), its specification
sheet and the drawing of its connectors, both pictures; so what the sheets and
the photos say was read by eye into BOARDS below. A product that is not there,
or whose page is laid out otherwise, stops the build. The sheets and drawings
that are transparent PNGs are put on white: black on nothing reads as black.

A chip is given with where it comes from: the product's page, the marking on
the chip in the photo, or the header of Vatilon's own firmware for the model.
A sheet says only "Fullhan 2K"; a board none of the three names has no chip.

The PCB's marking is said in words and is not an alias (but T41Y's, below): Vatilon puts one
marking on boards with different chips (MF5XG53N-V1: #699), and an owner's
marking would land on the wrong one. For the same reason one photo can stand
on two pages (T41Q's is T62Q's).
"""

import argparse
import hashlib
import html
import io
import json
import os
import re
import sys
import tarfile

import smtsec
import vatilon

SOURCE = {"id": "vatilon", "name": "Vatilon", "url": "https://www.vatilon.com/cpzx",
          "note": "Vatilon's (Huishi's) IP camera boards and cloud camera modules from its site: photos, "
                  "specification sheets and connector pinouts (captured 2026)."}
PAGE, PHOTO, FIRMWARE = "page", "photo", "firmware"
FROM = {PAGE: ("产品页面", "Vatilon's page"), PHOTO: ("照片中的芯片丝印", "marked on the chip in the photo"),
        FIRMWARE: ("厂商固件", "Vatilon's firmware for it")}

# Rows of a sheet that whole families share: audio in, audio out, lights, IO, other.
CDS = "CDS 硬红外、软红外、软白光（软光敏支持 PWM）"
CDS_DRV = CDS + "，板载驱动（可选）"
IO4 = "IRCUT、复位、报警输入、报警输出"
IO5 = IO4 + "、预留接口"
AF = "可扩展支持 AF 电动镜头"
LINE = "音频线输出，可扩展内置功放电路"
SPK3, SPK2 = "扬声器 SPK 输出（最大支持 3W 4Ω喇叭）", "扬声器 SPK 输出（最大支持 2W 4Ω喇叭）"
FH38 = ("音频 MIC 输入", LINE, CDS, IO4, AF)
FH32 = ("音频 MIC 输入", "不支持板载模拟音频输出", CDS, "IRCUT、复位", "")
POE = ("音频 MIC 输入", LINE, "板载灯板驱动电路，支持双光 PWM", IO4, "板载 POE 供电电路，支持标准 POE 协议")
MS1 = ("音频 MIC 输入*1 路", SPK3, CDS, IO5, AF)
MS2 = ("音频 MIC 输入*2 路", SPK3, CDS, IO5, AF)
MH = ("音频 MIC 输入*1 路", SPK2, CDS, "IRCUT、复位、自定义功能 2 组、预留扩展接口", AF)
PTZ = ("音频 MIC 输入", "内置功放电路", CDS_DRV, "IRCUT、复位", "可扩展 IO")
PTZ2 = ("音频 MIC 输入", "内置功放电路", CDS, "IRCUT、复位", "可扩展 IO")
DOME2 = ("音频 MIC 输入", "内置功放电路", CDS, "IRCUT、复位", "可扩展 IO：支持报警输出入输出、状态指示灯、AF 电动镜头")
IF26 = "1 路复位"

FH2K, FH3K, NEW = "富瀚 2K 方案主控", "富瀚 3K 方案主控", "全新 ISP 架构 "
H5 = "H.265、H.264"

# code: chip, where it is from, sensor, the sheet's chipset row, its shared
# rows, codec, main stream, power, size, the PCB marking in the photo.
BOARDS = {
    "H2C": ("FH8626V200", PHOTO, "", '富瀚 3MP 方案主控+1/3" 3MP CMOS', FH32, "Smart H.264", "2304*1296，1-15 帧/秒", "DC12V / 100mA", "32*32*10mm", "MF51G83C-V1"),
    "H2D": ("SSC377", FIRMWARE, "", NEW + '方案主控+1/2.8" 2MP SONY CMOS', MS1, H5, "1920*1080，1-60 帧/秒", "DC12V / 120mA", "42*40*10mm（38 模组孔位）", "MS37XS27N-V1"),
    "H2S": ("FH8852V210", FIRMWARE, "IMX307", FH2K + '+1/2.8" SONY 2MP CMOS', ("音频 MIC 输入", "支持板载模拟音频输出", CDS, IO4, "支持扩展 IO，扩展 AF 电动镜头、TF 卡"), H5, "1920*1080，1-30 帧/秒", "DC12V / 120mA", "38*38*10mm", "MF5XS07N-V1"),
    "IF2653-32V1": ("FH8626V100", PHOTO, "GC2053", 'FH8626+1/2.9" GC2053', ("1 路音频 MIC 输入", "1 路音频线输出", "", IF26, ""), "H.264", "1920*1080，1-20 帧/秒", "DC12V / POE", "32*32*10mm", "IF2653-32V1"),
    "IF2653-V3": ("FH8626V100", PHOTO, "GC2053", 'FH8626+1/2.9" GC2053', ("支持", "1 路 SPEAK 输出", "", IF26, "存储卡和 WIFI：扩展板"), "H.264", "1920*1080，5-20 帧/秒", "DC12V / POE", "38*38*10mm", "IF2653-V3"),
    "H41": ("FH8852V201", FIRMWARE, "", FH2K + '+1/2.9" 4MP CMOS', FH38, H5, "2560*1440，1-25 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF5XG53N-V1"),
    "H42": ("FH8852V201", FIRMWARE, "", FH2K + '+1/3" 4MP CMOS', FH38, H5, "2560*1440，1-25 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF51G83H-V1.1"),
    "H42P": ("FH8852V201", PHOTO, "", FH2K + '+1/3" 4MP CMOS', POE, H5, "2560*1440，1-30 帧/秒", "POE / DC12V 110mA", "60*38*10mm", ""),
    "H43": ("FH8852V201", FIRMWARE, "", FH2K + '+1/3" 4MP CMOS', FH38, H5, "2560*1440，1-25 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF51G53H-V2"),
    "H44": ("Hi3516CV608", FIRMWARE, "", NEW + '2K 方案主控+1/3" 4MP CMOS', ("音频 MIC 输入*1 路", "LINE 线输出", CDS, "IRCUT、复位", ""), H5, "2560*1440，1-30 帧/秒", "DC12V / 90mA", "38*38*10mm", "MH10G53N-V3"),
    "H4C": ("", "", "", FH2K + '+1/2.9" 4MP CMOS', FH32, H5, "2560*1440，1-25 帧/秒", "DC12V / 110mA", "32*32*10mm", "MF5XG53C-V2"),
    "H4H": ("FH8852V210", FIRMWARE, "", FH2K + '+1/2.9" 4MP CMOS', FH38, H5, "2560*1440，1-30 帧/秒", "DC12V / 110mA", "38*38*10mm", "PX3-V1"),
    "H4P": ("FH8852V210", FIRMWARE, "", FH2K + '+1/2.9" 4MP CMOS', POE, H5, "2560*1440，1-30 帧/秒", "POE / DC12V 110mA", "60*38*10mm", ""),
    # The sheet's size row repeats another board's 32*32; its text and the site say this.
    "H4Z": ("", "", "", FH2K + '+1/2.9" 4MP CMOS', ("不支持", "不支持", "不支持", "复位", ""), H5, "2560*1440，1-25 帧/秒", "DC12V / 110mA", "37mm*φ18mm", ""),
    "PA2": ("FH8852V200", PAGE, "", FH2K + '+1/2.9" 4MP CMOS', FH38, H5, "2560*1440，1-30 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF5XG53N-V1"),
    "H53": ("SSC377", FIRMWARE, "", NEW + '2.5K 方案主控+1/3" 5MP CMOS', MS1, H5, "2880*1664，1-30 帧/秒", "DC12V / 120mA", "42*40*10mm（38 模组孔位）", "MS37XG53N-V1"),
    "H54": ("Hi3516CV610", FIRMWARE, "", NEW + '2.5K 方案主控+1/3" 5MP CMOS', MH, H5, "2880*1616，1-30 帧/秒", "DC12V / 100mA", "38*38*10mm", "MH10G53N-V3"),
    "H5A": ("Hi3516CV610", FIRMWARE, "", NEW + '2.5K 方案主控+1/1.8" 5MP CMOS', MH, H5, "2880*1616，1-30 帧/秒", "DC12V / 110mA", "38*38*10mm", "MH10A88N-V1"),
    "H5B": ("SSC377", FIRMWARE, "", NEW + '2.5K 方案主控+1/1.8" 5MP CMOS', MS1, H5, "2880*1664，1-30 帧/秒", "DC12V / 120mA", "42*40*10mm（38 模组孔位）", "MS37XA10N-V1"),
    "PA4": ("FH8852V200", PAGE, "", FH2K + '+1/3" 5MP CMOS', FH38, H5, "2880*1616，1-25 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF5XG53N-V1"),
    "H62": ("FH8852V310", PAGE, "", FH3K + '+1/3" 6MP CMOS', FH38, H5, "3200*1800，1-25 帧/秒", "DC12V / 110mA", "38*38*10mm", "MF51G53H-V2"),
    "H80": ("Hi3516CV610", FIRMWARE, "", NEW + '4K 方案主控+1/3" 8MP CMOS', MH, H5, "3840*2160，1-20 帧/秒", "DC12V / 120mA", "38*38*10mm", "MH10G53N-V3"),
    "H81": ("SSC378DE", FIRMWARE, "", NEW + '4K 方案主控+1/2.7" 8MP CMOS', MS2, H5, "3840*2160，1-30 帧/秒", "DC12V / 130mA", "42*40*10mm", "MS37XG13N-V1"),
    "H82": ("Hi3516CV610", FIRMWARE, "", NEW + '4K 方案主控+1/2.7" 8MP CMOS', MS2, H5, "3840*2160，1-20 帧/秒", "DC12V / 120mA", "38*38*10mm", "MH10G13N-V2"),
    "H8D": ("SSC378DE", PHOTO, "", NEW + '4K 方案主控+1/2.8" SONY 8MP CMOS', MS2, H5, "3840*2160，1-30 帧/秒", "DC12V / 150mA", "42*40*10mm", "MS37XS15N-V1"),
    "H8S": ("FH8858V200", PAGE, "", '富瀚 4K 方案主控+1/2.8" SONY 8MP CMOS', FH38, H5, "3840*2160，1-15 帧/秒", "DC12V / 150mA", "38*38*10mm", "PC11-V1"),
    "PB4": ("FH8856V200", PAGE, "GC8053", '富瀚 4K 方案主控+1/3" 8MP CMOS', ("1 路音频 MIC 输入", "1 路音频线输出，可扩展扬声器", "", IF26, "存储卡：可扩展支持"), H5, "3840*2160，1-15 帧/秒", "DC12V / POE", "38*38*10mm", "MF5XG53N-V1"),
    "T40Q": ("FH8852V201", FIRMWARE, "", FH2K + '+1/3" 4MP CMOS', PTZ, H5, "2560*1440，1-25 帧/秒", "DC12V / 150mA", "38*52.5*10mm", "MF5XG83Q-V1"),
    "T40Y": ("FH8852V201", FIRMWARE, "", FH2K + '+1/2.9" 4MP CMOS', PTZ, H5, "2560*1440，1-25 帧/秒", "DC5V / 350mA", "38*52.5*10mm", "MF5XG83Y-V1.1"),
    "T41N": ("FH8852V201", FIRMWARE, "", FH2K + '+1/3" 4MP CMOS', PTZ, H5, "2560*1440，1-25 帧/秒", "DC12V / 150mA", "38*38*10mm + 38*22*5mm", "MF51G03N-V1"),
    "T41Q": ("FH8852V201", FIRMWARE, "", FH2K + '+1/3" 4MP CMOS', DOME2, H5, "2560*1440，1-25 帧/秒", "DC12V / 150mA", "38*52.5*10mm", "MF51G03Q-V1"),
    "T41Y": ("FH8852V201", PHOTO, "", FH2K + '+1/3" 4MP CMOS', PTZ2, H5, "2560*1440，1-25 帧/秒", "DC5V / 350mA", "38*52.5*10mm", "MF51G03Y-V1"),
    "T51Q": ("FH8852V200", PHOTO, "", FH2K + '+1/2.9" 5MP CMOS', PTZ, H5, "2880*1616，1-25 帧/秒", "DC12V / 160mA", "38*52.5*10mm", "MF5XG53Q-V1.2"),
    "T51Y": ("FH8852V200", PHOTO, "", FH2K + '+1/2.9" 5MP CMOS', PTZ, H5, "2880*1616，1-25 帧/秒", "DC5V / 350mA", "38*52.5*10mm", "XF5X-V4.2"),
    "T62N": ("", "", "", FH3K + '+1/3" 6MP CMOS', PTZ, H5, "3200*1800，1-20 帧/秒", "DC12V / 150mA", "38*38*10mm + 38*22*5mm", "MF51G03N-V1"),
    "T62Q": ("FH8852V310", PHOTO, "", FH3K + '+1/3" 6MP CMOS', DOME2, H5, "3200*1800，1-20 帧/秒", "DC12V / 150mA", "38*52.5*10mm", "MF51G03Q-V1"),
    "T62Y": ("", "", "", FH3K + '+1/3" 6MP CMOS', PTZ2, H5, "3200*1800，1-20 帧/秒", "DC5V / 350mA", "38*52.5*10mm", "MF51G03Y-V1"),
}
# T41Y is the board owners sent as MF51G03Y-V1: the same marking and FH8852V201,
# and that unit's firmware, WS03T, is Vatilon's for the T41 series.
ALIASES = {"IF2653-V3": ["IF26C", "IF26N"], "T41Y": ["MF51G03Y-V1"]}

LABELS = {"芯片组": "Chipset", "音频输入": "Audio in", "音频输出": "Audio out", "灯板功能": "Light board",
          "IO 功能": "IO", "其他": "Other", "编码格式": "Video coding", "主码流": "Main stream", "供电": "Power supply",
          "设备尺寸": "Size"}

# Longest first; what the dictionary leaves in Chinese stops the build.
ZH_EN = {
    "富瀚 3MP 方案主控": "Fullhan 3MP SoC", "富瀚 2K 方案主控": "Fullhan 2K SoC", "富瀚 3K 方案主控": "Fullhan 3K SoC",
    "富瀚 4K 方案主控": "Fullhan 4K SoC", "全新 ISP 架构 ": "New-ISP ", "方案主控": "SoC",
    "1 路音频 MIC 输入": "1 microphone input", "音频 MIC 输入*1 路": "1 microphone input", "音频 MIC 输入*2 路": "2 microphone inputs",
    "音频 MIC 输入": "Microphone input", "音频线输出，可扩展内置功放电路": "Line out, optional on-board amplifier",
    "不支持板载模拟音频输出": "No on-board analog audio output", "支持板载模拟音频输出": "On-board analog audio output",
    "扬声器 SPK 输出（最大支持 ": "Speaker output (up to ", "Ω喇叭）": "Ω)", "LINE 线输出": "Line out",
    "1 路音频线输出，可扩展扬声器": "1 line out, optional speaker", "1 路音频线输出": "1 line out", "1 路 SPEAK 输出": "1 speaker output",
    "内置功放电路": "Built-in amplifier", "CDS 硬红外、软红外、软白光（软光敏支持 PWM）": "Hardware IR by photoresistor, software IR and white light (PWM)",
    "，板载驱动（可选）": ", optional on-board driver", "板载灯板驱动电路，支持双光 PWM": "On-board light driver, dual light with PWM",
    "IRCUT、复位": "IR-cut, reset", "、报警输入、报警输出": ", alarm in, alarm out", "、预留接口": ", spare connector",
    "、自定义功能 2 组、预留扩展接口": ", 2 custom IOs, spare expansion connector", "1 路复位": "Reset", "复位": "Reset",
    "支持扩展 IO，扩展 AF 电动镜头、TF 卡": "Expandable IO, motorized AF lens, TF card", "可扩展支持 AF 电动镜头": "Expandable to a motorized AF lens",
    "板载 POE 供电电路，支持标准 POE 协议": "On-board PoE supply, standard PoE", "可扩展 IO：支持报警输出入输出、状态指示灯、AF 电动镜头":
    "Expandable IO: alarm in and out, status LED, motorized AF lens", "可扩展 IO": "Expandable IO",
    "存储卡和 WIFI：扩展板": "Memory card and Wi-Fi: on an expansion board", "存储卡：可扩展支持": "Memory card: expandable",
    "不支持": "None", "支持": "Yes", " 帧/秒": " fps", "，": ", ", "（38 模组孔位）": " (38 mm module's mounting holes)",
    "、": ", ", "（": " (", "）": ")",
}
# The site's own lines about its boards.
SITE_EN = {
    "索尼 307 BSI 200万像素，传承经典黑光": "Sony 307 BSI, 2 MP, classic black-light imaging",
    "主控Sensor部位沉金+毛细孔设计，更利于散热，提高黑光极限状态下的图像性能": "Immersion gold and vias under the sensor for better cooling and a better picture in near darkness",
    "大面积沉金，更优异的散热性能及抑制高温时PCB板微变形跑焦，保持图像长久清晰通透": "Large immersion gold areas: better cooling, and no loss of focus from the PCB warping in heat",
    "2.0mm板厚:抑制线路干扰,抑制跑焦,抗高温": "2.0 mm PCB: less interference, no loss of focus, heat resistant",
    "差异化IPC+POE一体板": "IP camera and PoE on one board", "一万次通断高强度测试": "Tested with 10,000 power cycles",
    "POE稳态下超低发热量": "Very little heat in steady PoE operation", "大型PCB面积,更利于散热": "A large PCB, for better cooling",
    "内置灯板IC,提高整机稳定性": "Light driver IC on board, for a more stable camera",
    "优化器件布置,低照图像更优": "Component layout optimised for low light", "适配通用海螺半球及枪机外壳": "Fits common conch dome and bullet housings",
    "新增协议,更新超能全网通": "New protocols, works with most vendors' recorders", "新增协议，更新超能全网通": "New protocols, works with most vendors' recorders",
    "纳米碳陶瓷蜂窝散热器,比铝片温度低3℃以上": "Nano-carbon ceramic honeycomb heatsink, over 3 °C cooler than aluminium",
    "纳米碳陶瓷蜂窝散热器，比铝片温度低3℃以上": "Nano-carbon ceramic honeycomb heatsink, over 3 °C cooler than aluminium",
    "采用富瀚DSP新主控，0.5T算力，人形识别更精准": "new Fullhan SoC with 0.5 TOPS, more accurate person detection",
    "富瀚DSP新主控，0.5T算力，人形识别更精准": "New Fullhan SoC with 0.5 TOPS, more accurate person detection",
    "采用FH新主控，0.5T算力，人形识别更精准": "new Fullhan SoC with 0.5 TOPS, more accurate person detection", "性价比之选": "Good value",
    "宽动态HDR低照度CMOS传感器": " HDR low-light CMOS sensor", "黑光级超低照度CMOS传感器": " black-light ultra-low-light CMOS sensor",
    "星光级低照度CMOS传感器": " starlight low-light CMOS sensor", "超低照度CMOS传感器": " ultra-low-light CMOS sensor",
    "低照度CMOS传感器": " low-light CMOS sensor", "CMOS 单板": "CMOS, single board",
    "采用FH新主控": "new Fullhan SoC", "采用Mstar+SONY方案": "MStar + Sony", "采用Mstar+GC方案": "MStar + GalaxyCore",
    "采用Star+SONY方案": "SigmaStar + Sony", "采用海思方案": "HiSilicon", "采用富瀚2K方案": "Fullhan 2K", "采用富瀚2K主控方案": "Fullhan 2K SoC",
    "采用全新ISP架构 2.5K主控海思方案": "new ISP, HiSilicon 2.5K SoC", "采用全新ISP架构 2K主控海思方案": "new ISP, HiSilicon 2K SoC",
    "采用全新ISP架构 2.5K主控方案": "new ISP, 2.5K SoC", "采用FH方案": "Fullhan SoC", "采用": "", "方案": "",
    "单板": "single board", "双板": ", two boards", "尺寸": "size", "38板的安装孔位": "a 38 mm board's mounting holes",
    "标准单层37mm*φ18mm规格": "single board, 37 mm × φ18 mm", "标准单片38mm*52.5mm规格": "single board, 38 × 52.5 mm",
    "双片38*38+38*22(mm)规格": "two boards, 38 × 38 + 38 × 22 mm",
    "支持红外灯、暖/白光灯和双光灯": "IR, warm/white and dual light", "支持红外灯、暖白光灯和双光灯": "IR, warm white and dual light",
    "支持红外灯、暖光灯、双光灯": "IR, warm and dual light", "支持红外灯、暖光灯、双光": "IR, warm and dual light",
    "支持红外灯和双光源灯板等": "IR and dual-light boards",
    "支持音频，人形双光及画框功能和复位功能": "audio, person-triggered dual light, framing and reset",
    "支持音频，人形双光及画框功能": "audio, person-triggered dual light and framing", "支持音频功能和复位功能": "audio and reset",
    "支持ONVIF和超能全网通多种协议": "ONVIF and other vendors' protocols", "支持ONVIF和全网通多种协议": "ONVIF and other vendors' protocols",
    "支持全网通和ONVIF协议": "ONVIF and other vendors' protocols", "smart超低码率视频编码": "Smart low-bitrate video",
    "视频编码": " video", "支持扩音喇叭功能": "loudspeaker support", "支持 0.5T 算力": "0.5 TOPS", "带0.5T算力": "0.5 TOPS",
    "多种算法定制化": "custom algorithms", "支持双码流": "two streams", "主码流分辨率": "main ", "副码流分辨率": "sub ",
    "支持人形检测和画框": "person detection and framing", "人形精确度和画框能力大幅度提升": "much more accurate person detection and framing",
    "支持2.4G和5G双频WIFI，内置蓝牙配网": "Dual-band 2.4 and 5 GHz Wi-Fi, set up over Bluetooth",
    "小球机板：WIFI+可接有线": "PTZ dome board: Wi-Fi, wired network optional", "摇头机板，只支持：WIFI": "Pan-tilt board: Wi-Fi only",
    "小球机模组5MP": "PTZ dome module, 5 MP", "摇头机模组5MP": "Pan-tilt module, 5 MP", "枪机双板": "Bullet camera, two boards",
    "小球机板6MP": "PTZ dome board, 6 MP", "摇头机板6MP": "Pan-tilt board, 6 MP", "供电": " supply",
    "SmartH265视频压缩算法": "Smart H.265 compression", "Smart视频压缩算法": "Smart compression", "智能视频压缩算法": "Smart compression",
    "高画质、低码流": "good picture at a low bitrate", "支持双向音频": "Two-way audio", "人形检测": "person detection", "移动侦测": "motion detection",
    "手机报警等通知方式": "alerts on the phone", "支持超长时间录像": "long recording",
    "支持Micro SD卡及云端存储": "Micro SD card and cloud storage", "最大128G TF卡及云端存储": "TF card up to 128 GB and cloud storage",
    "系统备份": "system backup", "支持扩展有线网口": "Wired network port can be added", "支持有线网口": "Wired network port",
    "预置位功能": "Presets", "定点巡航": "patrol", "智能追踪": "smart tracking",
    "，": ", ", "；": "; ", "。": ". ", "：": ": ", "”": '"', "、": ", ",
}
HAN = re.compile(r"[\u3000-\u303f\u3400-\u9fff\uff00-\uffef]")


def to_en(t, words):
    for k in sorted(words, key=len, reverse=True):
        t = t.replace(k, words[k])
    t = re.sub(r"[ \t]+", " ", t.replace("POE", "PoE"))
    t = re.sub(r"(?<=[,;:])(?=[A-Za-z])|(?<=size:)(?=\d)", " ", t)
    t = re.sub(r"(?<=\dmm)(?=[a-wyz])", ", ", t)
    t = re.sub(r" +([,.;])", r"\1", t)
    t = re.sub(r"(?m)^(\d), ", r"\1. ", t)
    t = re.sub(r"(?m)(^(?:\d\. )?|\. )([a-z])", lambda m: m[1] + m[2].upper(), t)
    return re.sub(r"(?m)[, ]+$", "", t)


# What each kind is, as the site says it of the cloud modules.
ROLE = {"Q": ("小球机模组", "PTZ dome camera module"), "Y": ("摇头机模组", "pan-tilt camera module"), "N": ("枪机双板模组", "two-board bullet camera module")}


def name_of(code, b):
    """What the board is, both languages: the class and size its sheet gives."""
    mp = re.search(r"(\d+)MP", b[3])
    mp = mp[1] if mp else "2"
    if code.startswith("T"):
        zh, en = ROLE[code[-1]]
        return f"{mp}MP {zh}", f"{mp} MP Wi-Fi {en}"
    size = b[8].split("*10mm")[0].replace("mm*", "*").removesuffix("mm").replace("*", "×")
    poe = code in ("H4P", "H42P")
    return (f"{mp}MP 网络摄像机主板" + ("（板载 POE）" if poe else ""),
            f"{mp} MP IP camera board, {size} mm" + (", PoE on board" if poe else ""))


def read_by_eye(code, b):
    """The rows no sheet has: the chip, with where it is known from, and the
    marking of the PCB in the photo, with the boards that share it."""
    rows = []
    if b[0]:
        zh, en = FROM[b[1]]
        rows.append((["处理器", f"{b[0]}（{zh}）"], ["Processor", f"{b[0]} ({en})"]))
    if b[9]:
        shared = sorted(c for c, o in BOARDS.items() if o[9] == b[9] and c != code)
        rows.append((["主板丝印", b[9] + (f"（与 {'、'.join(shared)} 相同，刷机前请核对芯片）" if shared else "")],
                     ["PCB marking", b[9] + (f" (also on {', '.join(shared)}: check the chip before flashing)" if shared else "")]))
    return rows


def sections(page, pictures):
    """The page's pictures by where they stand: the gallery, the sheet, the
    connectors' drawings."""
    page = re.sub(r"(?is)<(style|script)[^>]*>.*?</\1>", "", page)
    end = page.find("上一个")
    pin = max(page.find("接口定义", end), page.find("接口说明", end))
    out = {"gallery": [], "sheet": [], "pinout": []}
    done = set()
    for m in vatilon.PICTURES.finditer(page):
        u = "https://img.wanwang.xin" + m[1]
        if u in pictures and u not in done:
            done.add(u)
            out["gallery" if m.start() < end else "pinout" if 0 < pin < m.start() else "sheet"].append(u)
    return out


def picture(src):
    """A picture's bytes and extension: as it came, or on white where it is
    transparent."""
    from PIL import Image
    raw = open(src, "rb").read()
    im = Image.open(io.BytesIO(raw))
    im.load()
    ext = {"JPEG": ".jpg", "PNG": ".png"}[im.format]
    if im.mode not in ("RGBA", "LA", "PA") and "transparency" not in im.info:
        return raw, ext
    im = im.convert("RGBA")
    if im.getextrema()[3][0] == 255:
        return raw, ext
    white = Image.new("RGBA", im.size, "white")
    white.alpha_composite(im)
    buf = io.BytesIO()
    white.convert("RGB").save(buf, "PNG", optimize=True)
    return buf.getvalue(), ext


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cap")
    ap.add_argument("out")
    args = ap.parse_args()
    products = json.load(open(os.path.join(args.cap, "capture.json")))["products"]
    log = {}
    with open(os.path.join(args.cap, "log.jsonl")) as f:
        for line in f:
            e = json.loads(line)
            if e.get("status") == 200 and e.get("file"):
                log[e["url"]] = os.path.join(args.cap, e["file"])

    stored, models, seen = {}, [], set()
    for pid in sorted(products, key=int):
        p = products[pid]
        # FH8626+GC2053(IF2653-32V1): the board's own code is the marking.
        code = (re.search(r"\(([^)]+)\)", p["name"]) or [None, p["name"]])[1].strip()
        if code not in BOARDS or code in seen:
            sys.exit(f"{pid} {p['name']}: not in BOARDS, or twice")
        seen.add(code)
        b = BOARDS[code]
        at = sections(smtsec.script_text(open(log[p["script"]], "rb").read()), set(p["pictures"]))
        if len(at["gallery"]) < 2 or len(at["sheet"]) != 1 or not at["pinout"]:
            sys.exit(f"{pid} {code}: {({k: len(v) for k, v in at.items()})}, not the layout read here")
        named = [(k, f"photo-{i + 1}", u) for i, u in enumerate(at["gallery"])
                 for k in ["photo_front" if i == 0 else "photo_back" if i == 1 and code != "H4Z" else "photo_other"]]
        named += [("pinout", f"pinout-{i + 1}", u) for i, u in enumerate(at["pinout"])]
        named += [("photo_other", "spec-sheet", at["sheet"][0])]
        files = []
        for kind, name, u in named:
            data, ext = picture(log[u])
            path = f"files/{hashlib.sha256(data).hexdigest()}{ext}"
            stored[path] = data
            files.append({"kind": kind, "name": f"{code}-{name}{ext}", "path": path})
        soc, _, sensor, chipset, shared, codec, stream, power, size, _ = b
        zh = [["芯片组", chipset]]
        zh += [[l, v] for l, v in zip(["音频输入", "音频输出", "灯板功能", "IO 功能", "其他"], shared) if v]
        zh += [["编码格式", codec], ["主码流", stream], ["供电", power], ["设备尺寸", size]]
        en = [[LABELS[l], to_en(v, ZH_EN)] for l, v in zh]
        for z, e in read_by_eye(code, b):
            zh.append(z)
            en.append(e)
        name_zh, name_en = name_of(code, b)
        short = re.sub(r"(?i)<br\s*/?>", "\n", p["short"] or "")
        short = "\n".join(re.sub(r"\s+", " ", l).strip() for l in html.unescape(short).split("\n")).strip()
        group, mp = p["categories"][0].split(" / ")
        entry = {"maker": "huishi", "code": code, "aliases": ALIASES.get(code, []),
                 "category": f"{ {'网络摄像机': 'IP Camera', '云摄像机模组': 'Cloud Camera Module'}[group]} / {int(mp[:-1]) // 100} MP",
                 "texts": {"zh": {"name": name_zh, "features": short},
                           "en": {"name": name_en, "features": to_en(short, SITE_EN)}},
                 "original": ["zh"], "translated_from": "zh",
                 "specs": {"zh": zh, "en": en}, "tags": [],
                 "links": [{"kind": "source_page", "label": "vatilon.com", "url": f"{vatilon.SITE}/productinfo/{pid}.html"}],
                 "files": files}
        if soc:
            entry["soc_label"] = soc
        if sensor:
            entry["sensor"] = sensor
        models.append(entry)
    if missing := set(BOARDS) - seen:
        sys.exit(f"not in the capture: {sorted(missing)}")
    left = {x for m in models for x in [*(v for t in [m["texts"]["en"]] for v in t.values()), *(c for r in m["specs"]["en"] for c in r)] if HAN.search(x)}
    if left:
        sys.exit("not in the dictionary:\n  " + "\n  ".join(sorted(left)))

    manifest = {"source": dict(SOURCE), "models": models}
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    manifest["source"]["ref"] = "sha256:" + hashlib.sha256(raw).hexdigest()[:16]
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    with tarfile.open(args.out, "w", format=tarfile.PAX_FORMAT) as t:
        for name, data in [("manifest.json", raw), *sorted(stored.items())]:
            ti = tarfile.TarInfo(name)
            ti.size, ti.mtime, ti.mode = len(data), 0, 0o644
            t.addfile(ti, io.BytesIO(data))
    h = hashlib.sha256(open(args.out, "rb").read()).hexdigest()
    print(f"vatilon: {len(models)} models, {sum('soc_label' in m for m in models)} with a chip, "
          f"{sum('sensor' in m for m in models)} with a sensor, {len(stored)} files; sha256 {h}", file=sys.stderr)


if __name__ == "__main__":
    main()
