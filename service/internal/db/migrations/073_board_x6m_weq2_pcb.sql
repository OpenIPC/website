-- The IPG-X6M-WEQ2 is built on IPC-RM1-BLK650V200-3MD2A-WIFI-BLE V2.02: the
-- PCB drawing in Xiongmai's data sheet for it has that marking and 07235958,
-- as the photo in owner report r-jp68wcv7 does. The PCB is a board of its own
-- since that report, so its page and the module's name each other.
INSERT INTO board_links (model_id, source, position, kind, label, target_model_id)
SELECT l.model_id, 'contributor', 0, l.kind, t.model, t.id
FROM (VALUES
    ('xiongmai-ipg-x6m-weq2', 'pcb', 'xiongmai-ipc-rm1-blk650v200-3md2a-wifi-ble'),
    ('xiongmai-ipc-rm1-blk650v200-3md2a-wifi-ble', 'on_pcb', 'xiongmai-ipg-x6m-weq2')
) AS l (model_id, kind, target)
JOIN board_models m ON m.id = l.model_id
JOIN board_models t ON t.id = l.target
WHERE EXISTS (SELECT 1 FROM board_sources WHERE id = 'contributor')
ON CONFLICT (model_id, source, position) DO NOTHING;
