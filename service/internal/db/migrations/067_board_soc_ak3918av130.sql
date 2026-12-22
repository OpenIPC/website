-- The catalogue has the AK3918AV130 now. Boards whose source names it, left
-- without a SoC while it had none, take it. soc_label stays as its source
-- wrote it.
UPDATE board_models SET soc = 'ak3918av130'
WHERE soc IS NULL AND lower(replace(soc_label, ' ', '')) = 'ak3918av130';
