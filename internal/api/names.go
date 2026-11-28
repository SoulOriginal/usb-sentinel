// SPDX-License-Identifier: GPL-2.0-or-later

package api

// The one Go definition of the session API names (design section 8). Keep in
// sync with widget/contents/code/names.js and the install.sh header.
const (
	BusName    = "io.github.usbsentinel.Sentinel"
	ObjectPath = "/io/github/usbsentinel/Sentinel"
	Interface  = "io.github.usbsentinel.Sentinel1"

	// ErrorPrefix starts every error name the service returns; core.ErrorName
	// supplies the rest ("QueueFull", "Cancelled", …).
	ErrorPrefix = Interface + ".Error."

	// PlasmoidID is the tray widget's package id (widget/metadata.json),
	// which the daemon's self-check looks for.
	PlasmoidID = "io.github.usbsentinel.tray"

	// The keys of SetPreferences(a{sv}); each value is a string.
	PrefDefaultAnswer    = "defaultAnswer"    // "allow-once" or "allow-mode"
	PrefConnectedNotices = "connectedNotices" // "kde", "unknown" or "never"
)

const (
	dbusName        = "org.freedesktop.DBus"
	dbusPath        = "/org/freedesktop/DBus"
	ownerChanged    = dbusName + ".NameOwnerChanged"
	propsIface      = dbusName + ".Properties"
	propsChanged    = propsIface + ".PropertiesChanged"
	introspectIface = dbusName + ".Introspectable"
	snapshotProp    = "Snapshot"
)

// introspection describes the exported object; TestIntrospection pins it to
// the widget's calls.
const introspection = `<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">
<node>
 <interface name="org.freedesktop.DBus.Introspectable">
  <method name="Introspect"><arg name="xml" type="s" direction="out"/></method>
 </interface>
 <interface name="org.freedesktop.DBus.Properties">
  <method name="Get"><arg name="interface" type="s" direction="in"/><arg name="name" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
  <method name="GetAll"><arg name="interface" type="s" direction="in"/><arg name="props" type="a{sv}" direction="out"/></method>
  <method name="Set"><arg name="interface" type="s" direction="in"/><arg name="name" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
  <signal name="PropertiesChanged"><arg name="interface" type="s"/><arg name="changed" type="a{sv}"/><arg name="invalidated" type="as"/></signal>
 </interface>
 <interface name="io.github.usbsentinel.Sentinel1">
  <property name="Snapshot" type="s" access="read"><annotation name="org.freedesktop.DBus.Property.EmitsChangedSignal" value="true"/></property>
  <method name="Attach"/>
  <method name="Detach"/>
  <method name="AllowMode"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="AllowOnce"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="AllowDevice"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="Dismiss"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="BlockNow"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="BlockMode"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="BlockDevice"><arg name="device" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="RemoveRule"><arg name="rule" type="u" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="ForgetDevice"><arg name="key" type="s" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="ForgetMode"><arg name="key" type="s" direction="in"/><arg name="mode" type="s" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="SetModeRule"><arg name="mode" type="s" direction="in"/><arg name="target" type="s" direction="in"/><arg name="request" type="u" direction="out"/></method>
  <method name="Undo"><arg name="request" type="u" direction="in"/><arg name="undo" type="u" direction="out"/></method>
  <method name="StartUsbGuard"><arg name="request" type="u" direction="out"/></method>
  <method name="Refresh"/>
  <method name="SetPreferences"><arg name="preferences" type="a{sv}" direction="in"/></method>
  <method name="Show"/>
  <signal name="AttentionRequested"><arg name="key" type="s"/></signal>
  <signal name="CommandFinished"><arg name="request" type="u"/><arg name="ok" type="b"/><arg name="message" type="s"/></signal>
  <signal name="ShowRequested"/>
 </interface>
</node>
`
