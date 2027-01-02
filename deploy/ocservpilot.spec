# The Go executable is already built, and is identical in both role packages.
%global __os_install_post %{nil}
%global _build_id_links none
%global debug_package %{nil}
Name: ocservpilot-%{role}
Version: %{pilot_version}
Release: %{pilot_release}
Summary: OcservPilot %{role} for monitoring ocserv nodes
License: AGPL-3.0-only
Vendor: GentleKingson/ocserv-pilot
URL: https://github.com/GentleKingson/ocserv-pilot
Requires: systemd, ca-certificates, tar, util-linux, /usr/sbin/alternatives, shadow-utils, coreutils, rpm
Requires(pre): systemd, coreutils
Requires(post): systemd, shadow-utils, /usr/sbin/alternatives, coreutils
Requires(preun): systemd, /usr/sbin/alternatives, util-linux
%if "%{role}" == "agent"
Requires: sudo, gawk
Requires(pre): sudo
Requires(post): sudo
Requires(preun): gawk
%endif

%description
OcservPilot %{role} for monitoring and managing ocserv nodes.

%install
mkdir -p %{buildroot}
cp -a %{payload}/. %{buildroot}/

%pre -p /bin/bash -f %{_topdir}/rpm-pre
DPKG_MAINTSCRIPT_PACKAGE=%{name}
if [ -e /usr/bin/ocpilot-%{role} ] || [ "$1" -gt 1 ]; then set -- upgrade; else set -- install; fi
rpm_install=yes

%post -p /bin/bash -f %{_sourcedir}/postinst
DPKG_MAINTSCRIPT_PACKAGE=%{name}
set -- configure
rpm_release=%{version}-%{release}

%preun -p /bin/bash -f %{_sourcedir}/prerm
[ "$1" -eq 0 ] || exit 0
DPKG_MAINTSCRIPT_PACKAGE=%{name}
set -- remove
rpm_install=yes

%postun
if [ "$1" -eq 0 ]; then systemctl daemon-reload; fi

%files
/usr/bin/ocpilot-%{role}
/usr/lib/systemd/system/%{name}.service
/usr/share/doc/%{name}
/usr/share/%{name}
%ghost /usr/share/%{name}/configured
%if "%{role}" == "agent"
/etc/ocservpilot/disconnect-hook
%else
/usr/lib/systemd/system/%{name}-upgrade.socket
/usr/lib/systemd/system/%{name}-upgrade@.service
%endif
