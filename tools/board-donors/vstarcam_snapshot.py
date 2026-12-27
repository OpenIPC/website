"""Build the vstarcam snapshot: VStarcam's cameras.

  python3 tools/board-donors/vstarcam_snapshot.py \\
    ~/reports/boards-catalogue/donors/raw/vstarcam ~/reports/boards-catalogue/donors/snapshots/vstarcam-snapshot.tar

Reads vstarcam.py's capture. One entry per camera, maker vstarcam: a page's
title ends with its code (AOV双目枪球机AG622DR). Where it names two with a
specification for each (CS995DR/CG995DR, the Wi-Fi and the 4G one) they are two
cameras: the chips can differ. With one specification for both, the second code
is an alias. Recorders, kits, solar panels and the alarm button are left out.

- chip: what the specification's processor row says, and nothing where it
  says only the maker (君正, 海思). Hi608 is VStarcam's short for the
  Hi3516CV608 (it writes 海思Hi608, and Hi3516CRNCV608 for the same cameras'
  battery versions). A family without its variant (T23) stays as written, and
  resolves to no chip of the catalogue;
- specs: the rows in ROWS, in Chinese as written and in English and Russian
  by TERMS; a value TERMS does not cover whole is left out of those two;
- features: the page's own lines in Chinese, the common ones in the others;
- the page's picture.
"""

import argparse
import collections
import hashlib
import html
import io
import json
import os
import re
import sys
import tarfile

from PIL import Image

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from snapshot import Files  # noqa: E402

SOURCE = {"id": "vstarcam", "name": "VStarcam", "url": "https://www.vstarcam.cn",
          "note": "VStarcam's cameras from its Chinese site: specifications and a photo of each, with the chip and the "
                  "sensor where the page names them (captured 2026)."}
HAN = re.compile(r"[\u3000-\u303f\u3400-\u9fff\uff00-\uffef]")
NOT_CAMERAS = re.compile(r"套件|套装|NVR|报警器|^N8\d*-|^N8209")

ROWS = {
    "处理器": ("Processor", "Процессор"), "主处理器": ("Processor", "Процессор"), "CPU/图像传感器": ("Processor / sensor", "Процессор / сенсор"),
    "内存": ("Memory", "Память"), "图像传感器": ("Sensor", "Сенсор"), "传感器": ("Sensor", "Сенсор"), "镜头": ("Lens", "Объектив"),
    "可视角度": ("Field of view", "Угол обзора"), "镜头可视角度": ("Field of view", "Угол обзора"), "镜头/可视角度": ("Lens / field of view", "Объектив / угол обзора"),
    "清晰度": ("Resolution", "Разрешение"), "多码流": ("Video streams", "Видеопотоки"), "压缩标准": ("Video compression", "Сжатие видео"), "码率": ("Bitrate", "Битрейт"),
    "码率/最大帧率": ("Bitrate / max. frame rate", "Битрейт / макс. частота кадров"), "最低照度": ("Min. illumination", "Мин. освещённость"), "夜视": ("Night vision", "Ночная съёмка"),
    "云台控制角度": ("Pan and tilt", "Поворот и наклон"), "云台": ("Pan and tilt", "Поворот и наклон"), "旋转角度": ("Pan and tilt", "Поворот и наклон"),
    "输入": ("Microphone", "Микрофон"), "输出": ("Speaker", "Динамик"), "压缩标准/码率": ("Audio compression", "Сжатие аудио"),
    "无线网络": ("Wi-Fi", "Wi-Fi"), "无线频率": ("Wi-Fi band", "Диапазон Wi-Fi"), "国内Cat1": ("4G Cat.1 (China)", "4G Cat.1 (Китай)"), "海外Cat4": ("4G Cat.4 (abroad)", "4G Cat.4 (за рубежом)"),
    "网络接口": ("Ethernet", "Ethernet"), "网络协议": ("Protocols", "Протоколы"), "外置TF卡": ("Memory card", "Карта памяти"), "额定电压": ("Rated voltage", "Напряжение"),
    "电源": ("Power", "Питание"), "供电": ("Power supply", "Источник питания"), "充电电压": ("Charging voltage", "Напряжение зарядки"), "功耗": ("Power consumption", "Потребление"),
    "工作环境": ("Working environment", "Условия эксплуатации"), "产品尺寸": ("Size", "Размеры"), "尺寸": ("Size", "Размеры"), "重量": ("Weight", "Вес"),
}

# Longest first, in values; what is still Chinese after them is not used.
TERMS = {
    "逐行扫描": ("progressive scan ", "с прогрессивной развёрткой "), "高质量的": ("", ""), "1 兆": ("1 MP ", "1 Мп "), "1兆": ("1 MP ", "1 Мп "), "图像传感器": (" sensor", " сенсор"), "CMOS传感器": ("CMOS sensor", "CMOS-сенсор"),
    "传感器": ("sensor", "сенсор"), "星光级": (" starlight ", " starlight "), "英寸": ('" ', '" '), "像素可选": ("resolution optional", "разрешение на выбор"), "PCB兼容": ("same PCB", "та же плата"), "一体模组": ("module ", "модуль "),
    "双画面": ("two views", "два изображения"), "嵌入式": ("embedded ", "встраиваемый "), "君正": ("Ingenic ", "Ingenic "), "海思": ("HiSilicon ", "HiSilicon "), "清微": ("TsingMicro ", "TsingMicro "), "摄像头：": ("", ""),
    "左边枪机": ("left fixed", "левый неподвижный"), "右边枪机": ("right fixed", "правый неподвижный"), "两边小球机": ("side domes", "боковые поворотные"), "中间": ("middle", "средний"), "枪机": ("fixed", "неподвижный"), "球机": ("PTZ", "поворотный"),
    "标准镜头直径": ("standard lens, diameter ", "стандартный объектив, диаметр "), "标准镜头": ("standard lens ", "стандартный объектив "), "镜头直径": ("lens diameter ", "диаметр объектива "), "变焦镜头": ("x zoom lens", "× зум-объектив"),
    "长焦镜头+短焦镜头组合": ("long and short focus lenses", "длинно- и короткофокусный объективы"), "一体式模组": (" built in", " в сборе"), "一体式": (" built in", " в сборе"), "广角镜头": (" wide-angle lens", " широкоугольный объектив"), "高清": ("HD ", "HD "),
    "光学变焦": ("x optical zoom", "× оптический зум"), "倍": ("", ""), "焦距": ("focal length ", "фокусное расстояние "), "光圈": (" aperture ", " диафрагма "), "定焦": (" fixed", " фикс."), "镜头": (" lens", " объектив"),
    "对角可视": ("diagonal ", "диагональ "), "可视角度": ("field of view ", "угол обзора "), "对角": (" diagonal ", " диагональ "), "对焦": (" diagonal", " диагональ"), "水平旋转": ("pan ", "поворот "), "水平": ("horizontal ", "гориз. "), "垂直": ("vertical ", "верт. "),
    "APP控制": (" by app", " из приложения"), "手动调节": (" by hand", " вручную"), "安装直接可以360旋转安装": ("360° mount", "крепление на 360°"), "旋转角度": ("", ""), "度": ("", ""),
    "主码流": ("main", "основной"), "子码流": ("sub", "дополнительный"), "超高清": ("high", "высокое"), "普清": ("low", "низкое"), "JPEG抓拍": ("JPEG snapshot", "снимок JPEG"),
    "CBR/VBR 两种码率控制模式,且输出码率范围为": ("CBR/VBR, ", "CBR/VBR, "), "（差值）": (" (interpolated)", " (интерполяция)"), "（插值）": (" (interpolated)", " (интерполяция)"),
    "彩色模式": ("colour", "цвет"), "黑白模式": ("black and white", "ч/б"), "彩色": ("colour", "цвет"), "黑白夜视": ("black-and-white night vision", "ч/б ночная съёмка"), "黑光全彩夜视": ("black-light full-colour night vision", "полноцветная ночная съёмка black light"),
    "全彩夜视": ("full-colour night vision", "полноцветная ночная съёмка"), "智能夜视": ("smart night vision", "умная ночная съёмка"), "黑白": ("black and white", "ч/б"), "支持": ("", ""), "可选": (" optional", " на выбор"),
    "双滤光片自动切换": ("IR-cut, automatic", "ИК-фильтр с автопереключением"), "照射距离": ("range ", "дальность "), "单红外光源": (" IR LEDs", " ИК-светодиодов"), "颗双色双光源灯": (" two-colour LEDs", " двухцветных светодиодов"), "颗双色双光源": (" two-colour LEDs", " двухцветных светодиодов"),
    "双光源": ("dual light", "двойная подсветка"), "暖光灯": (" warm LEDs", " тёплых светодиодов"), "激光灯": (" laser LEDs", " лазерных светодиодов"), "红蓝报警灯": (" red and blue alarm LEDs", " красно-синих сигнальных светодиодов"), "贴片": ("", ""), "不发光": (" invisible", " невидимых"), "大功率": (" high-power", " мощных"),
    "光敏自动识别光线亮暗切换": ("switched by light sensor", "переключение по датчику света"), "光敏自动识别光线切换": ("switched by light sensor", "переключение по датчику света"), "软光敏自动切换": ("switched by software", "программное переключение"), "红外夜视": ("IR night vision", "ИК ночная съёмка"), "星光夜视": ("starlight night vision", "ночная съёмка starlight"), "夜视": ("night vision ", "ночная съёмка "), "红外灯": (" IR LEDs", " ИК-светодиодов"), "白光灯": (" white LEDs", " белых светодиодов"), "白光": (" white LEDs", " белых светодиодов"), "红外": (" IR", " ИК"), "小夜灯补光": ("night light", "ночник"), "波长": (" wavelength", " длина волны"),
    "颗": ("", ""), "个": ("", ""), "米": (" m", " м"), "内置": ("built in, ", "встроенный, "), "外接": ("external, ", "внешний, "), "外置": ("external, ", "внешний, "), "麦克风": (" microphone", " микрофон"), "高音质喇叭": ("hi-fi speaker", "динамик hi-fi"), "无喇叭": ("none", "нет"), "喇叭": (" speaker", " динамик"),
    "编解码标准": ("", ""), "AP 模式": ("AP mode", "режим AP"), "双频": (" dual band", " два диапазона"), "自适应": (" auto", " авто"), "以太网口": (" Ethernet port", " порт Ethernet"), "接口": (" port", " порт"), "无网口": ("none", "нет"),
    "欧洲": ("Europe", "Европа"), "欧版": ("Europe", "Европа"), "日版": ("Japan", "Япония"), "美版": ("America", "Америка"), "澳版": ("Australia", "Австралия"), "等网络协议": ("", ""), "等网络 协议": ("", ""), "等": ("", ""),
    "最高支持": ("up to ", "до "), "可支持": ("up to ", "до "), "不支持": ("none", "нет"), "卡": (" card ", " "), "格式": ("", ""), "标准POE": ("standard PoE", "стандартный PoE"), "常电": ("", ""), "或": (" or ", " или "),
    "自带": ("", ""), "电池供电": (" battery", " аккумулятор"), "聚合物电池": (" polymer battery", " полимерный аккумулятор"), "电池": (" battery", " аккумулятор"), "毫安": (" mAh", " мА·ч"), "太阳能板子": (" solar panel", " солнечная панель"), "太阳能板": (" solar panel", " солнечная панель"),
    "可配带": ("optional ", "дополнительно "), "可搭配": ("optional ", "дополнительно "), "瓦": (" W", " Вт"), "最大节": ("", ""), "供电": (" power", " питание"),
    "休眠待机电流": ("standby ", "ожидание "), "休眠待机": ("standby ", "ожидание "), "休眠电流": ("standby ", "ожидание "), "AOV模式": ("AOV ", "AOV "), "工作电流": ("working ", "работа "), "工作温度": ("temperature", "температура"), "工作湿度": ("humidity ", "влажность "), "工作": ("working", "работа"),
    "最大功率": ("max. power", "макс. мощность"), "额定功率": ("rated power", "номинальная мощность"), "功率": ("power", "мощность"), "额定": ("rated", "номинальная"), "全功能开启": ("everything on", "всё включено"), "红外灯开启": ("IR on", "ИК включена"), "暖光灯开启": ("warm light on", "тёплый свет включён"), "云台开启": ("moving", "в движении"),
    "裸机尺寸": ("camera", "камера"), "裸机": ("camera", "камера"), "产品尺寸": ("camera", "камера"), "摄像机": ("camera", "камера"), "彩盒包装尺寸": ("box", "коробка"), "包装尺寸": ("box", "коробка"), "彩盒": ("box", "коробка"), "包装": ("box", "коробка"), "长": ("L", "Д"), "宽": ("W", "Ш"), "高": ("H", "В"),
    "净重": ("net", "нетто"), "毛重": ("gross", "брутто"), "约": ("about ", "около "), "待定": ("TBD", "TBD"), "（注：以实物为准）": ("", ""), "（以实物为准）": ("", ""), "无": ("none", "нет"),
    "200万": ("2 MP", "2 Мп"), "300万": ("3 MP", "3 Мп"), "100万": ("1 MP", "1 Мп"), "400万": ("4 MP", "4 Мп"), "500万": ("5 MP", "5 Мп"), "800万": ("8 MP", "8 Мп"),
}
PUNCT = {"，": ", ", "；": "; ", "。": "", "：": ": ", "、": ", ", "（": " (", "）": ") ", "－": "-", "～": "–", "．": ".", "４": "4", "　": " "}

# Names: what the camera is, then what sets it apart.
NOUNS = {
    "枪球联动摄像机": ("fixed and PTZ camera", "неподвижная и поворотная камера"), "枪球联动": ("fixed and PTZ camera", "неподвижная и поворотная камера"), "枪球机": ("fixed and PTZ camera", "неподвижная и поворотная камера"),
    "云台枪机": ("pan-tilt bullet camera", "поворотная цилиндрическая камера"), "枪机": ("bullet camera", "цилиндрическая камера"), "水滴球机": ("drop-shaped PTZ camera", "каплевидная поворотная камера"), "云台球机": ("PTZ dome camera", "поворотная купольная камера"),
    "球机": ("PTZ dome camera", "поворотная купольная камера"), "半球机": ("dome camera", "купольная камера"), "卡片机": ("cube camera", "компактная камера"), "云台网络摄像机": ("pan-tilt camera", "поворотная камера"), "双向云台摄像机": ("pan-tilt camera", "поворотная камера"),
    "云台摄像机": ("pan-tilt camera", "поворотная камера"), "云台机": ("pan-tilt camera", "поворотная камера"), "摇头摄像机": ("pan-tilt camera", "поворотная камера"), "摇头语音摄像机": ("pan-tilt camera with two-way audio", "поворотная камера с двусторонней связью"), "双云台按键摄像机": ("camera with two pan-tilt heads and a call button", "камера с двумя поворотными головами и кнопкой вызова"),
    "口袋相机": ("pocket camera", "карманная камера"), "门铃": ("doorbell", "видеозвонок"), "随身记录仪": ("body camera", "нагрудный регистратор"), "看护摄像机": ("home camera", "домашняя камера"), "家用摄像机": ("home camera", "домашняя камера"), "狩猎摄像机": ("trail camera", "фотоловушка"), "宠物智能摄像机": ("pet camera", "камера для питомцев"),
    "观宠摄像机": ("pet camera", "камера для питомцев"), "网络摄像机": ("camera", "камера"), "摄像机壁灯": ("wall light with a camera", "настенный светильник с камерой"), "按键机": ("camera with a call button", "камера с кнопкой вызова"), "摄像机": ("camera", "камера"), "网络摄像": ("camera", "камера"), "变焦机": ("zoom camera", "камера с зумом"), "WiFi机": ("camera", "камера"),
}
MODS = {
    "400万": ("4 MP", "4 Мп"), "500万": ("5 MP", "5 Мп"), "超清": ("", ""), "极清": ("", ""), "高清": ("", ""), "智能": ("", ""), "小巧": ("compact", "компактная"), "纤巧": ("slim", "тонкая"), "迷你": ("mini", "мини"), "微型": ("mini", "мини"), "小型": ("small", "малая"), "轻型": ("light", "лёгкая"),
    "便携": ("portable", "портативная"), "2K": ("2K", "2K"), "4G": ("4G", "4G"), "5G双频": ("dual-band Wi-Fi", "два диапазона Wi-Fi"), "双频": ("dual-band Wi-Fi", "два диапазона Wi-Fi"), "WiFi": ("Wi-Fi", "Wi-Fi"), "无线": ("wireless", "беспроводная"), "AOV": ("AOV", "AOV"), "超低功耗": ("low-power", "с низким потреблением"), "微功耗": ("low-power", "с низким потреблением"),
    "低功耗": ("low-power", "с низким потреблением"), "太阳能": ("solar", "на солнечной батарее"), "电池": ("battery", "на аккумуляторе"), "室外": ("outdoor", "уличная"), "户外": ("outdoor", "уличная"), "庭院": ("outdoor", "уличная"), "室内": ("indoor", "для помещений"), "防水": ("waterproof", "влагозащищённая"),
    "黑光全彩": ("black-light full-colour", "полноцветная ночью"), "全彩夜视": ("full-colour", "полноцветная ночью"), "全彩": ("full-colour", "полноцветная ночью"), "双光源": ("dual-light", "двойная подсветка"), "泛光灯": ("floodlight", "с прожектором"), "声光报警": ("siren and light alarm", "со звуковой и световой тревогой"),
    "双PIR": ("dual-PIR", "два PIR-датчика"), "三目变焦": ("three-lens zoom", "три объектива с зумом"), "四目变焦": ("four-lens zoom", "четыре объектива с зумом"), "五目变焦": ("five-lens zoom", "пять объективов с зумом"), "双目变焦": ("dual-lens zoom", "два объектива с зумом"), "四镜头变焦": ("four-lens zoom", "четыре объектива с зумом"),
    "双目双画面": ("dual-lens, two-view", "два объектива, два изображения"), "双镜头双画面": ("dual-lens, two-view", "два объектива, два изображения"), "四目四画面": ("four-lens, four-view", "четыре объектива, четыре изображения"), "四摄四画面": ("four-lens, four-view", "четыре объектива, четыре изображения"), "双画面": ("two-view", "два изображения"), "三画面": ("three-view", "три изображения"), "三画": ("three-view", "три изображения"),
    "单目": ("single-lens", "один объектив"), "双目": ("dual-lens", "два объектива"), "三目": ("three-lens", "три объектива"), "四目": ("four-lens", "четыре объектива"), "双镜头": ("dual-lens", "два объектива"), "三镜头": ("three-lens", "три объектива"), "四镜头": ("four-lens", "четыре объектива"), "一台顶三台": ("three-lens", "три объектива"),
    "5倍变焦": ("5x zoom", "зум 5×"), "18倍变焦": ("18x zoom", "зум 18×"), "30倍变焦": ("30x zoom", "зум 30×"), "18倍光学变焦": ("18x optical zoom", "оптический зум 18×"), "光学变焦": ("optical zoom", "оптический зум"), "变焦": ("zoom", "с зумом"), "窗贴": ("window-mount", "с креплением на окно"), "语音": ("two-way audio", "двусторонняя связь"),
    "双向通话": ("two-way audio", "двусторонняя связь"), "一键呼叫": ("call-button", "с кнопкой вызова"), "拍照": ("photo", "со снимком"), "家用智联": ("", ""), "独家私模": ("", ""), "私模": ("", ""), "监控": ("", ""), "电瓶车侦测": ("e-bike detection", "обнаружение электровелосипедов"), "烟雾/可燃气探测": ("smoke and gas detection", "датчик дыма и газа"),
    "烟火识别": ("smoke and fire detection", "обнаружение дыма и огня"), "明火识别": ("fire detection", "обнаружение огня"), "火点侦测": ("fire detection", "обнаружение огня"), "AI鸟类识别": ("bird recognition", "распознавание птиц"),
}
FEATURES = {
    "人体移动智能侦测，智能报警推送": ("Person detection with alerts", "Обнаружение людей и уведомления"), "移动智能侦测，智能报警推送": ("Motion detection with alerts", "Детекция движения и уведомления"), "AI人形追踪，自动跟拍录像": ("Person tracking", "Слежение за человеком"),
    "ISP图像处理技术，保留真实色彩": ("ISP processing for true colours", "Обработка ISP, естественные цвета"), "F2.0大光圈，多倍进光量，夜视更清晰": ("F2.0 aperture", "Диафрагма F2.0"), "F1.0超大光圈，多4倍进光量，夜视更清晰": ("F1.0 aperture", "Диафрагма F1.0"),
    "远程主动唤醒，双向语音对讲": ("Remote wake-up, two-way audio", "Удалённое пробуждение, двусторонняя связь"), "全双工双向对讲": ("Full-duplex two-way audio", "Полнодуплексная двусторонняя связь"), "双光源，日夜全彩": ("Dual light, full colour day and night", "Двойная подсветка, цвет днём и ночью"),
    "双芯灯板，支持日夜全彩模式": ("Dual light, full colour day and night", "Двойная подсветка, цвет днём и ночью"), "双光源灯板，支持日夜全彩模式": ("Dual light, full colour day and night", "Двойная подсветка, цвет днём и ночью"), "双芯灯板，支持全彩夜视": ("Dual light, full-colour night vision", "Двойная подсветка, цвет ночью"), "红外白光一体灯板，支持日夜全彩模式": ("Dual light, full colour day and night", "Двойная подсветка, цвет днём и ночью"),
    "柔光灯设计，24H呈现全彩画面": ("Soft light, full colour round the clock", "Мягкий свет, цвет круглые сутки"), "黑光全彩，无补光灯也呈现彩色画面": ("Full colour at night without light", "Цвет ночью без подсветки"), "黑白夜视全彩夜视可选": ("Black-and-white or full-colour night vision", "Ч/б или цветная ночная съёмка"),
    "低功耗系统优化": ("Low-power system", "Система с низким потреблением"), "快速启动，400ms内开始录像": ("Starts recording within 400 ms", "Запись начинается за 400 мс"), "低功耗,长电兼容设计": ("Works on battery or mains", "Работа от аккумулятора или сети"),
    "双路实时录像，守护多方向": ("Two views recorded at once", "Одновременная запись двух изображений"), "三路实时录像，守护多方向": ("Three views recorded at once", "Одновременная запись трёх изображений"), "四路实时录像，守护多方向": ("Four views recorded at once", "Одновременная запись четырёх изображений"), "双画面无视觉盲区，一台顶两台": ("Two views, no blind spots", "Два изображения без слепых зон"),
    "枪球联动，自动变焦": ("PTZ follows the fixed camera, automatic zoom", "Поворотный модуль следует за неподвижным, автозум"), "4G连接，稳定在线": ("4G", "4G"), "4G全网通连接": ("4G", "4G"), "4G连网，无线快速便捷": ("4G", "4G"), "4G稳定连接": ("4G", "4G"), "WiFi连网，无需布置网线": ("Wi-Fi", "Wi-Fi"), "WiFi连网，无线快速便捷": ("Wi-Fi", "Wi-Fi"), "无线连接(2.4/5G)": ("Wi-Fi 2.4 and 5 GHz", "Wi-Fi 2,4 и 5 ГГц"),
    "5200mAh电池供电，低电提醒": ("5200 mAh battery", "Аккумулятор 5200 мА·ч"), "6000mAh电池供电，低电提醒": ("6000 mAh battery", "Аккумулятор 6000 мА·ч"), "8000mAh电池供电，低电提醒": ("8000 mAh battery", "Аккумулятор 8000 мА·ч"), "2K超清": ("2K", "2K"), "400W超高清": ("4 MP", "4 Мп"), "200W超高清": ("2 MP", "2 Мп"),
    "持续AOV模式录像一秒一帧，24小时全实时录像，持久续航": ("AOV: one frame a second, round the clock", "AOV: кадр в секунду круглые сутки"), "持续AOV模式录像一秒一帧": ("AOV: one frame a second", "AOV: кадр в секунду"), "支持AOV工作模式": ("AOV mode", "Режим AOV"), "默认AOV工作模式": ("AOV mode by default", "Режим AOV по умолчанию"), "AOV低功耗7×24小时全天候录": ("AOV round the clock", "AOV круглые сутки"),
    "AI模型算法，智能联动追踪，人形特征分析框定": ("Person detection, framing and tracking", "Обнаружение, выделение и слежение за людьми"), "自定义报警音，声光同步，多重应用场景": ("Custom alarm sound with light", "Свой звук тревоги со светом"), "报警语音提示，绘图警戒报警，支持自定义语音": ("Voice alerts, drawn alarm zones", "Голосовые предупреждения, зоны тревоги"),
    "超大广角监控，六电机云台操控，灵活旋转，360度无遮挡": ("Wide angle, six-motor pan-tilt", "Широкий угол, шестимоторный поворот"), "超大广角监控，三向云台，水平270°，垂直90°，灵活旋转，360度无遮挡": ("Wide angle, 270° pan and 90° tilt", "Широкий угол, поворот 270° и наклон 90°"), "手机远程，随时随地观看": ("Viewing from a phone", "Просмотр с телефона"),
    "臻全彩夜视+黑白夜视，双光灯珠立体矩阵补光，全彩更清晰，夜视更明亮": ("Full-colour and black-and-white night vision, dual light", "Цветная и ч/б ночная съёмка, двойная подсветка"), "支持外接5V太阳能板，持续输送供电，设备不断电": ("5 V solar panel input", "Вход для солнечной панели 5 В"), "支持外接太阳能板，持续输送供电，设备不断电": ("Solar panel input", "Вход для солнечной панели"),
    "AI功能：支持明火检测，烟雾检测，火点识别，烟雾、火焰框定": ("Smoke and fire detection with framing", "Обнаружение дыма и огня с выделением"),
}


def text(s):
    return " ".join(html.unescape(re.sub(r"<[^>]+>", " ", s)).replace("\xa0", " ").split())


def value(v, i):
    """v in English (0) or Russian (1), or None where some of it stays Chinese."""
    for k in sorted(TERMS, key=len, reverse=True):
        v = v.replace(k, TERMS[k][i])
    for k, p in PUNCT.items():
        v = v.replace(k, p)
    v = re.sub(r"\s+([,;:)])", r"\1", re.sub(r"\(\s+", "(", " ".join(v.split())))
    v = re.sub(r"\(\s*\)|^[,;: ]+|[,;: ]+$", "", v.replace("MJPEF", "MJPEG").replace("Motion-JPEG", "MJPEG"))
    v = re.sub(r"\s+,", ",", re.sub(r"(,\s*)+", ", ", v)).strip()
    return v if v and not HAN.search(v) else None


def name_of(title, i):
    """The title without its codes: the noun, with what sets it apart before
    it in English and after it in Russian."""
    t = re.sub(r"\((白色|粉色)\)", "", re.sub(r"(?i)W-?i-?Fi", "WiFi", title))
    noun = next((k for k in sorted(NOUNS, key=len, reverse=True) if k in t), None)
    if noun:
        t = t.replace(noun, " ", 1)
    mods = []
    while t.strip():
        t = t.strip()
        k = next((k for k in sorted(MODS, key=len, reverse=True) if t.startswith(k)), None)
        if not k:
            sys.exit(f"name not covered: {title!r} at {t!r}")
        if MODS[k][i] and MODS[k][i] not in mods:
            mods.append(MODS[k][i])
        t = t[len(k):]
    if MODS["双频"][i] in mods and "Wi-Fi" in mods:
        mods.remove("Wi-Fi")
    n = NOUNS[noun or "摄像机"][i]
    s = " ".join([*mods, n]) if i == 0 else ", ".join([n, *mods])
    return s[0].upper() + s[1:]


CODE = re.compile(r"[A-Z]{1,3}\d[0-9A-Za-z]*(?:-[0-9A-Za-z]+)*(?:/[A-Z]{1,3}\d[0-9A-Za-z]*(?:-[0-9A-Za-z]+)*)*")


def split_title(title):
    """(what it is, its codes): the code is at the end."""
    m = [x for x in CODE.finditer(title)][-1]
    return (title[:m.start()] + title[m.end():]).strip(), [c.upper() for c in m[0].split("/")]


def chip_of(v):
    v = (v or "").upper()
    if re.search(r"HI608|HI3516C(RN)?CV608", v):
        return "Hi3516CV608"
    if re.search(r"HI3516C(RN)?CV610", v):
        return "Hi3516CV610"
    m = re.search(r"TX5110CV206|SSC33[57](?:DE)?|(?<!\d)T(?:23|31|32|40|41)[A-Z]{0,2}(?![A-Z0-9])", v)
    if m:
        return m[0]
    m = re.search(r"SIGMASTAR\s*(33[57](?:DE)?)", v)
    return "SSC" + m[1] if m else ""


def sensor_of(v):
    v = re.sub(r"\bOV 02N10", "OV02N10", v or "")
    m = re.search(r"(?<![A-Z0-9])(GC20C3|GC\d{4}|CV2005|OV02N10|SC235HAI|SP4329)(?![A-Z0-9])", v)
    return m[1] if m else ""


def specs_of(raw):
    """The page's specifications, one per camera: (lines before the table's
    head, rows). Two cameras stand one after the other or side by side."""
    tables = []
    for table in re.findall(r"<table.*?</table>", raw, re.S):
        trs = [[text(x) for x in re.findall(r"<t[dh][^>]*>(.*?)</t[dh]>", tr, re.S)] for tr in re.findall(r"<tr.*?</tr>", table, re.S)]
        if any(c.count("类别") == 2 for c in trs):
            half = [(c[:len(c) // 2], c[len(c) // 2 + 1:]) if len(c) % 2 and len(c) > 2 else (c, c) for c in trs]
            tables += [[h[0] for h in half], [h[1] for h in half]]
        else:
            tables.append(trs)
    out, lines, rows, late = [], [], [], []
    for trs in tables:
        for c in trs:
            c = c if len(c) < 4 else []
            if c[:1] == ["类别"]:
                if rows:
                    out.append((lines, rows))
                    lines, rows = [], []
                lines, rows = late if out else lines, []
                late = []
            elif len(c) == 1:
                (late if out or rows else lines).append(c[0])
            elif len(c) in (2, 3):
                rows.append((c[-2], c[-1]))
    out.append((lines, rows))
    return [(tidy(a), b) for a, b in out]


def tidy(lines):
    lines = [re.sub(r"^(?:[✮*]|\d+、)\s*", "", x).replace(" ，", "，").strip("；; ") for x in lines]
    return list(dict.fromkeys(x for x in lines if x and len(x) < 90 and not re.match(r"核心卖点|渠道定位|目标人群|应用场景", x)))


def picture(src):
    raw = open(src, "rb").read()
    with Image.open(io.BytesIO(raw)) as im:
        im.load()
        return {"JPEG": ".jpg", "PNG": ".png", "WEBP": ".webp"}[im.format], im.size


def entry_of(cap, p, what, codes, lines, rows, files, dropped):
    """The camera of one specification."""
    got = dict(reversed(rows))
    cpu = got.get("处理器") or got.get("主处理器") or got.get("CPU/图像传感器") or ""
    specs = {"zh": [], "en": [], "ru": []}
    for k, v in rows:
        if k not in ROWS or v in ("", "/", "N/A"):
            continue
        if [k, v] in specs["zh"]:
            continue
        specs["zh"].append([k, v])
        for i, lang in enumerate(("en", "ru")):
            t = value(v, i)
            if t:
                specs[lang].append([ROWS[k][i], t])
            elif i == 0:
                dropped[k, v] += 1
    texts = {"zh": {"name": what}, "en": {"name": name_of(what, 0)}, "ru": {"name": name_of(what, 1)}}
    if lines:
        texts["zh"]["features"] = "\n".join(lines)
    for i, lang in enumerate(("en", "ru")):
        t = list(dict.fromkeys(FEATURES[x][i] for x in lines if x in FEATURES))
        if t:
            texts[lang]["features"] = "\n".join(t)
    said = " ".join([what, *lines])
    wifi = bool(re.search(r"(?i)wi-?fi", said) or "无线网络" in got or "无线频率" in got)
    battery = "电池" in got.get("供电", "") + said or "太阳能" in what or p["section"] == "battery-camera"
    # AG, BG, CG, FG and HG are the 4G models of its code scheme.
    cell = bool(re.match(r"[A-Z]G\d", codes[0])) or "4G" in what or codes[0][0] != "A" and p["section"] == "4g-camera" or "4G" in said and not wifi
    link = "4G " if cell else "Wi-Fi " if wifi else ""
    entry = {"maker": "vstarcam", "code": codes[0], "aliases": codes[1:], "kind": "camera",
             "category": link + ("Battery Camera" if battery else "Camera"),
             "texts": texts, "original": ["zh"], "translated_from": "zh", "specs": specs, "tags": [],
             "links": [{"kind": "vendor_page", "label": "vstarcam.cn", "url": p["url"]}], "files": []}
    if chip_of(cpu):
        entry["soc_label"] = chip_of(cpu)
    if s := sensor_of(got.get("图像传感器") or got.get("传感器") or got.get("CPU/图像传感器")):
        entry["sensor"] = s
    if p["photo"]:
        ext, _ = picture(os.path.join(cap, p["photo"]["file"]))
        n, pth = files.add(p["photo"]["file"], f"{codes[0]}-photo{ext}", set())
        entry["files"].append({"kind": "photo_front", "name": n, "path": pth})
    return entry


def joined(models, codes):
    """Whether one of codes is a camera here already; its other codes then
    become that camera's aliases."""
    owners = [m for m in models.values() if {m["code"], *m["aliases"]} & set(codes)]
    if len(owners) > 1:
        sys.exit(f"{codes} are {[m['code'] for m in owners]}, listed as different cameras")
    for m in owners:
        m["aliases"] += [c for c in codes if c not in (m["code"], *m["aliases"])]
    return bool(owners)


def check():
    for title, want in {"AOV双目枪球机AG622DR": ("AOV双目枪球机", ["AG622DR"]), "无线防水摄像机CB54/BG54": ("无线防水摄像机", ["CB54", "BG54"]),
                        "4G 400万黑光全彩AOV电池球机F5T1-4G-AOV": ("4G 400万黑光全彩AOV电池球机", ["F5T1-4G-AOV"]), "AI鸟类识别 CB55P": ("AI鸟类识别", ["CB55P"])}.items():
        if split_title(title) != want:
            sys.exit(f"{title} reads as {split_title(title)}")
    for v, want in {"Hi3516CRNCV608": "Hi3516CV608", "海思HI608": "Hi3516CV608", "君正": "", "Hi3516": "", "T31ZL 1.5GHZ": "T31ZL", "Sigmastar 337DE": "SSC337DE",
                    "U SSC335(B版本) QFN88": "SSC335", "君正T40，200万双画面": "T40", "清微 TX5110CV206": "TX5110CV206", "Sigmastar": ""}.items():
        if chip_of(v) != want:
            sys.exit(f"{v} is the chip {chip_of(v)!r}")
    row = lambda *c: "<tr>" + "".join(f"<td>{x}</td>" for x in c) + "</tr>"
    side = "<table>" + row("A1", "", "B1") + row("类别", "类型", "参数", "", "类别", "类型", "参数") + row("采集", "处理器", "T23", "", "采集", "处理器", "T31") + "</table>"
    after = "<table>" + "".join(row(x) + row("类别", "类型", "参数") + row("采集", "处理器", y) for x, y in (("A1", "T23"), ("B1", "T31"))) + "</table>"
    for raw in (side, after, after.replace("</tr><tr><td>B1", "</tr></table><table><tr><td>B1")):
        if specs_of(raw) != [(["A1"], [("处理器", "T23")]), (["B1"], [("处理器", "T31")])]:
            sys.exit(f"two cameras read as {specs_of(raw)}")
    here = {"A1": {"code": "A1", "aliases": []}}
    if not joined(here, ["A1", "B1"]) or not joined(here, ["B1"]) or joined(here, ["C1"]) or here["A1"]["aliases"] != ["B1"]:
        sys.exit(f"a code listed again reads as {here}")
    both = entry_of("", {"section": "", "url": "", "photo": None}, "摄像机", ["A1"], [], [("CPU/图像传感器", "君正T40，GC2083")], None, collections.Counter())
    if (both.get("soc_label"), both.get("sensor")) != ("T40", "GC2083"):
        sys.exit(f"a processor and sensor row reads as {both}")
    if name_of("AOV双目枪球机", 0) != "AOV dual-lens fixed and PTZ camera":
        sys.exit(name_of("AOV双目枪球机", 0))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cap")
    ap.add_argument("out")
    args = ap.parse_args()
    check()
    with open(os.path.join(args.cap, "capture.json")) as f:
        pages = json.load(f)["pages"]
    files, models, out, dropped = Files(args.cap), {}, [], collections.Counter()
    for p in pages:
        with open(os.path.join(args.cap, p["file"]), encoding="utf-8", errors="replace") as f:
            raw = f.read()
        title = text(re.search(r"<title>(.*?)</title>", raw, re.S)[1]).split(" | ")[0]
        if NOT_CAMERAS.search(title):
            out.append(f"not a camera: {title}")
            continue
        what, codes = split_title(title)
        found = specs_of(raw)
        if len(codes) > 1 and len(found) == len(codes):
            each = [([c], *f) for c, f in zip(codes, found)]
        elif len(found) == 1:
            each = [(codes, *found[0])]
        else:
            sys.exit(f"{title}: {len(found)} specifications for {codes}")
        for own, lines, rows in each:
            if joined(models, own):
                out.append(f"already listed: {title}")
                continue
            models[own[0]] = entry_of(args.cap, p, what, own, lines, rows, files, dropped)
    left = {x for m in models.values() for l in ("en", "ru") for x in [*m["texts"][l].values(), *(c for r in m["specs"][l] for c in r)] if HAN.search(x)}
    if left:
        sys.exit("still Chinese:\n  " + "\n  ".join(sorted(left)))

    manifest = {"source": dict(SOURCE), "models": [models[c] for c in sorted(models)]}
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    manifest["source"]["ref"] = "sha256:" + hashlib.sha256(raw).hexdigest()[:16]
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    with tarfile.open(args.out, "w", format=tarfile.PAX_FORMAT) as t:
        def put(name, data):
            ti = tarfile.TarInfo(name)
            ti.size, ti.mtime, ti.mode = len(data), 0, 0o644
            t.addfile(ti, io.BytesIO(data))
        put("manifest.json", raw)
        for path in sorted(files.out):
            with open(files.out[path], "rb") as f:
                put(path, f.read())
    with open(args.out, "rb") as f:
        sum_ = hashlib.file_digest(f, "sha256").hexdigest()
    with open(args.out + ".untranslated.json", "w") as f:
        json.dump([[n, k, v] for (k, v), n in dropped.most_common()], f, ensure_ascii=False, indent=1)
    ms = models.values()
    print(f"vstarcam: {len(models)} cameras, {sum('soc_label' in m for m in ms)} with a chip, {sum('sensor' in m for m in ms)} with a sensor, "
          f"{sum(bool(m['files']) for m in ms)} with a photo, {sum(dropped.values())} values left in Chinese only; sha256 {sum_}", file=sys.stderr)
    print("\n".join("  " + x for x in out), file=sys.stderr)


if __name__ == "__main__":
    main()
