-- Device classes the stock Wink 4.3.60 lutron-core catalogue lacks. lutron-core
-- refuses to address any device whose class matches no DeviceInfo row listed in
-- SupportedDevices (AddressDeviceResponse Status 12). Each entry clones an
-- existing model's button layout. Idempotent: S62lutron-core applies it on
-- every start.

-- Pico reporting class 0x01070221 (newer than the catalogue; layout assumed
-- to be PJ-3BRL: on, favorite, off, raise, lower on components 2-6).
INSERT OR IGNORE INTO DeviceInfo (ModelNumber, DeviceClass, DeviceClassMask, Description,
	XMLDescription, LinkNodeTypeID, LinkTypeID, DeviceResetTimeout, ActionRequiredID)
SELECT 'Pico 0x01070221', 0x01070221, 0xFFFFFFFF, 'Pico (class 0x01070221)',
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

INSERT INTO ButtonInfo (DeviceInfoID, LedInfoID, ComponentNumber, ButtonGroupInfoID, ButtonNumber, ButtonTypeID)
SELECT n.DeviceInfoID, NULL, b.ComponentNumber, ng.ButtonGroupInfoID, b.ButtonNumber, b.ButtonTypeID
FROM ButtonInfo b JOIN DeviceInfo t ON t.DeviceInfoID = b.DeviceInfoID AND t.ModelNumber = 'PJ-3BRL',
	DeviceInfo n JOIN ButtonGroupInfo ng ON ng.DeviceInfoID = n.DeviceInfoID
WHERE n.ModelNumber = 'Pico 0x01070221'
AND NOT EXISTS (SELECT 1 FROM ButtonInfo WHERE DeviceInfoID = n.DeviceInfoID);
