package hostdriver

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	classPorts  = windows.GUID{Data1: 0x4d36e978, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}
	classModems = windows.GUID{Data1: 0x4d36e96d, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}
)

const (
	classRoot    = `SYSTEM\CurrentControlSet\Control\Class\`
	servicesRoot = `SYSTEM\CurrentControlSet\Services\`
)

// Devices lists the attached serial ports and modems, then the USB devices without a driver.
func (s System) Devices() ([]Driver, error) {
	out := []Driver{}
	for _, class := range []*windows.GUID{&classPorts, &classModems} {
		if err := each(class, "", windows.DIGCF_PRESENT, func(set windows.DevInfo, dev *windows.DevInfoData) {
			d := describe(set, dev)
			d.Port = portName(set, dev)
			s.readClass(&d, property(set, dev, windows.SPDRP_DRIVER))
			s.readService(&d)
			out = append(out, d)
		}); err != nil {
			return nil, err
		}
	}
	err := each(nil, "USB", windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, func(set windows.DevInfo, dev *windows.DevInfoData) {
		if property(set, dev, windows.SPDRP_DRIVER) != "" || property(set, dev, windows.SPDRP_SERVICE) != "" {
			return
		}
		d := describe(set, dev)
		d.Problems = append(d.Problems, "no driver is installed for it")
		out = append(out, d)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func each(class *windows.GUID, enumerator string, flags windows.DIGCF, do func(windows.DevInfo, *windows.DevInfoData)) error {
	set, err := windows.SetupDiGetClassDevsEx(class, enumerator, 0, flags, 0, "")
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}
	defer func() { _ = set.Close() }()
	for i := 0; ; i++ {
		dev, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("list devices: %w", err)
		}
		do(set, dev)
	}
}

func describe(set windows.DevInfo, dev *windows.DevInfoData) Driver {
	d := Driver{
		Name: property(set, dev, windows.SPDRP_FRIENDLYNAME), HardwareID: property(set, dev, windows.SPDRP_HARDWAREID),
		Service: property(set, dev, windows.SPDRP_SERVICE),
	}
	if d.Name == "" {
		d.Name = property(set, dev, windows.SPDRP_DEVICEDESC)
	}
	id, err := set.DeviceInstanceID(dev)
	if err != nil {
		id = "unknown"
		d.Problems = append(d.Problems, "device instance: "+err.Error())
	}
	d.Instance = id
	return d
}

// property is a text property, the first text of a list, or "".
func property(set windows.DevInfo, dev *windows.DevInfoData, p windows.SPDRP) string {
	v, err := set.DeviceRegistryProperty(dev, p)
	if err != nil {
		return ""
	}
	switch v := v.(type) {
	case string:
		return v
	case []string:
		if len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

func portName(set windows.DevInfo, dev *windows.DevInfoData) string {
	h, err := set.OpenDevRegKey(dev, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DEV, windows.KEY_QUERY_VALUE)
	if err != nil {
		return ""
	}
	k := registry.Key(h)
	defer func() { _ = k.Close() }()
	return text(k, "PortName")
}

func text(k registry.Key, name string) string {
	s, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return s
}

// readClass reads who made the installed driver, and its version, from the driver key of the device.
func (System) readClass(d *Driver, driverKey string) {
	if driverKey == "" {
		d.Problems = append(d.Problems, "no driver is installed for it")
		return
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, classRoot+driverKey, registry.QUERY_VALUE)
	if err != nil {
		d.Problems = append(d.Problems, "driver key: "+err.Error())
		return
	}
	defer func() { _ = k.Close() }()
	d.Provider, d.Version, d.Date, d.INF = text(k, "ProviderName"), text(k, "DriverVersion"), text(k, "DriverDate"), text(k, "InfPath")
}

// readService finds the file of the driver and checks it.
func (s System) readService(d *Driver) {
	if d.Service == "" {
		d.Problems = append(d.Problems, "Windows names no service for it")
		return
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesRoot+d.Service, registry.QUERY_VALUE)
	if err != nil {
		d.Problems = append(d.Problems, "service "+d.Service+": "+err.Error())
		return
	}
	defer func() { _ = k.Close() }()
	raw, _, err := k.GetStringValue("ImagePath")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		d.Problems = append(d.Problems, "service "+d.Service+": "+err.Error())
		return
	}
	win, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		d.Problems = append(d.Problems, "Windows folder: "+err.Error())
		return
	}
	path, ok := imagePath(raw, d.Service, win)
	if !ok {
		d.Problems = append(d.Problems, "the place of the driver file is not known: "+raw)
		return
	}
	f, err := s.File(path)
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
		return
	}
	d.File = &f
}
