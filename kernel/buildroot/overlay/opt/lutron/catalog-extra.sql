-- Device classes the stock Wink 4.3.60 lutron-core catalogue lacks. lutron-core
-- refuses to address any device whose class matches no DeviceInfo row listed in
-- SupportedDevices (AddressDeviceResponse Status 12). Each entry clones an
-- existing model's button layout. Idempotent: S62lutron-core applies it on
-- every start.

-- Pico class 0x01070221: 4 buttons, on / raise / lower / off on components
-- 8-11 (top to bottom, confirmed by presses). The button group and device
-- fields are cloned from PJ-3BRL.
INSERT OR IGNORE INTO DeviceInfo (ModelNumber, DeviceClass, DeviceClassMask, Description,
	XMLDescription, LinkNodeTypeID, LinkTypeID, DeviceResetTimeout, ActionRequiredID)
SELECT 'Pico 0x01070221', 0x01070221, 0xFFFFFFFF, 'Pico on/raise/lower/off (class 0x01070221)',
	XMLDescription, LinkNodeTypeID, LinkTypeID, DeviceResetTimeout, ActionRequiredID
FROM DeviceInfo WHERE ModelNumber = 'PJ-3BRL';

INSERT INTO SupportedDevices (DeviceInfoID)
SELECT DeviceInfoID FROM DeviceInfo WHERE ModelNumber = 'Pico 0x01070221'
AND NOT EXISTS (SELECT 1 FROM SupportedDevices JOIN DeviceInfo USING(DeviceInfoID)
	WHERE ModelNumber = 'Pico 0x01070221');

INSERT INTO ButtonGroupInfo (DeviceInfoID, DefaultButtonGroupTypeID, GroupNumber,
	ComponentNumber, MasterRaiseLowerTypeID)
SELECT n.DeviceInfoID, g.DefaultButtonGroupTypeID, g.GroupNumber, g.ComponentNumber, g.MasterRaiseLowerTypeID
FROM ButtonGroupInfo g JOIN DeviceInfo t ON t.DeviceInfoID = g.DeviceInfoID AND t.ModelNumber = 'PJ-3BRL',
	DeviceInfo n WHERE n.ModelNumber = 'Pico 0x01070221'
AND NOT EXISTS (SELECT 1 FROM ButtonGroupInfo WHERE DeviceInfoID = n.DeviceInfoID);

-- ButtonTypeID 5 Pico Preset, 6 Pico Raise, 7 Pico Lower
INSERT INTO ButtonInfo (DeviceInfoID, LedInfoID, ComponentNumber, ButtonGroupInfoID, ButtonNumber, ButtonTypeID)
SELECT n.DeviceInfoID, NULL, l.comp, g.ButtonGroupInfoID, l.num, l.type
FROM (SELECT 8 comp, 0 num, 5 type UNION ALL SELECT 9, 1, 6 UNION ALL SELECT 10, 2, 7 UNION ALL SELECT 11, 3, 5) l,
	DeviceInfo n JOIN ButtonGroupInfo g ON g.DeviceInfoID = n.DeviceInfoID
WHERE n.ModelNumber = 'Pico 0x01070221'
AND NOT EXISTS (SELECT 1 FROM ButtonInfo WHERE DeviceInfoID = n.DeviceInfoID);
