-- Two Huishi (Vatilon) cameras were one board under a misread name (#699).
-- The silkscreen is MF5XG53N-V1, not MF5XGS3N-V1, and Vatilon puts it on
-- boards with different chips: r-h6z8dnkm is an FH8852V200 (chip_id
-- 0x8852a200) with a GC4653, r-ug792xg8 and r-nsnsfacf one FH8852V201
-- (0x8852a201, another die) with a GC2053, whose U-Boot names it PS03H. The
-- board said FH8852V200 for both, and so offered the second the wrong U-Boot.
--
-- The first keeps the board, its id (the address people have) and the
-- marking; the second is a board of its own under its product name, since a
-- maker has one board per marking. Its reports are moved by `openipc reports
-- link`/`unlink`: nothing else may write those tables. The markings were
-- still filed under Fullhan, the maker the board had at first.
UPDATE board_models SET model = 'MF5XG53N-V1'
WHERE id = 'mf5xgs3n-v1' AND model = 'MF5XGS3N-V1';

UPDATE board_model_aliases SET maker_id = 'huishi', code_norm = 'MF5XG53N-V1', code_as_printed = 'MF5XG53N-V1'
WHERE maker_id = 'fullhan' AND code_norm = 'MF5XGS3N-V1' AND model_id = 'mf5xgs3n-v1';

INSERT INTO board_models (id, manufacturer_id, model, soc_label, kind, position)
SELECT 'huishi-ps03h', 'huishi', 'PS03H', 'FH8852V201', 'board',
       (SELECT max(position) + 1 FROM board_models WHERE manufacturer_id = 'huishi')
FROM board_models WHERE id = 'mf5xgs3n-v1' AND manufacturer_id = 'huishi'
ON CONFLICT (id) DO NOTHING;

-- PS03H and H41 are the new board's own markings now, not what one report's
-- publishing added to another board.
UPDATE board_model_aliases SET maker_id = 'huishi', model_id = 'huishi-ps03h', added_by_report = NULL
WHERE maker_id = 'fullhan' AND code_norm IN ('PS03H', 'H41') AND model_id = 'mf5xgs3n-v1'
  AND EXISTS (SELECT 1 FROM board_models WHERE id = 'huishi-ps03h');

INSERT INTO board_model_texts (model_id, source, locale, field, text, translated_from)
SELECT t.model_id, 'contributor', t.locale, 'description', t.text, t.translated_from
FROM (VALUES
    ('mf5xgs3n-v1', 'en', NULL,
     E'The board marked MF5XG53N-V1 with an FH8852V200.\nThe same marking is on the PS03H (H41), which has an FH8852V201: another chip, for which FH8852V200 firmware and U-Boot are wrong. Read the marking on the chip, or chipinfo in U-Boot, before flashing.'),
    ('mf5xgs3n-v1', 'ru', 'en',
     E'Плата с маркировкой MF5XG53N-V1 на FH8852V200.\nТакая же маркировка стоит на PS03H (H41), но там FH8852V201: это другой чип, прошивка и U-Boot для FH8852V200 ему не подходят. Перед прошивкой посмотрите маркировку на самом чипе или вывод chipinfo в U-Boot.'),
    ('mf5xgs3n-v1', 'zh', 'en',
     E'丝印为 MF5XG53N-V1、采用 FH8852V200 的主板。\nPS03H（H41）上也有相同的丝印，但它采用 FH8852V201：这是另一款芯片，FH8852V200 的固件和 U-Boot 不适用。刷机前请查看芯片上的丝印，或 U-Boot 中 chipinfo 的输出。'),
    ('huishi-ps03h', 'en', NULL,
     E'Sold as the H41; its U-Boot calls it PS03H. The board is marked MF5XG53N-V1 and has an FH8852V201.\nThe same marking is on a board with an FH8852V200, another chip: its firmware and U-Boot are wrong for this one.'),
    ('huishi-ps03h', 'ru', 'en',
     E'Продаётся как H41, в U-Boot называется PS03H. На плате маркировка MF5XG53N-V1, чип FH8852V201.\nТакая же маркировка есть на плате с FH8852V200, но это другой чип: прошивка и U-Boot от неё сюда не подходят.'),
    ('huishi-ps03h', 'zh', 'en',
     E'以 H41 的型号销售，U-Boot 中的名称为 PS03H。主板丝印为 MF5XG53N-V1，芯片为 FH8852V201。\n另一款采用 FH8852V200 的主板也有相同的丝印，但芯片不同：其固件和 U-Boot 不适用于本主板。')
) AS t (model_id, locale, translated_from, text)
JOIN board_models m ON m.id = t.model_id
WHERE EXISTS (SELECT 1 FROM board_sources WHERE id = 'contributor')
ON CONFLICT (model_id, source, locale, field) DO NOTHING;
