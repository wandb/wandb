//! Host metrics: memory, CPU, disk and network for the machine and a
//! process tree, read with sysinfo on every platform, plus the cgroup v2
//! limits and TCP counters that only procfs has (Linux). Scopes that ask
//! for host details also get the use of every core, the load averages,
//! uptime, swap, the CPU temperature and the process table.
//!
//! A reading that is missing skips the keys it feeds and is logged once.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::time::Instant;

use log::warn;
use sysinfo::{
    CpuRefreshKind, Disk, DiskRefreshKind, Disks, MemoryRefreshKind, Networks, Pid,
    ProcessRefreshKind, ProcessesToUpdate, System,
};

use crate::metrics::{self, Field, Readings, Sample, Scope};
use crate::monitors::Collector;
use crate::wandb_internal::{
    CpuCoreMetrics, CpuInfo, CpuMetrics, CpuSocketMetrics, DiskInfo, DiskUsageMetrics,
    EnvironmentRecord, GetMetadataRequest, HostMetrics, LoadMetrics, MemoryInfo, MemoryMetrics,
    ProcessMetrics, ProcessStats, SdkMetrics, SwapMetrics, SystemMetricsSample,
};

/// The host collector and the state it keeps between sweeps.
pub struct Host {
    /// Physical and logical CPU counts; 0 when unknown.
    cpus: (u32, u32),
    /// The identity of each CPU package.
    sockets: Vec<CpuSocketMetrics>,
    /// The package of each logical CPU, where sysfs reports it (Linux).
    package_of: HashMap<u32, u32>,
    state: Mutex<State>,
}

#[derive(Default)]
struct State {
    system: System,
    disks: Disks,
    networks: Networks,
    /// The process sets of the previous sweep. sysinfo measures CPU use
    /// between two refreshes, so a set is reported from its second sweep on.
    seen: HashSet<Tree>,
    /// The cgroup limits of each monitored pid.
    cgroups: HashMap<u32, Option<Cgroup>>,
    /// nr_periods and nr_throttled of each cpu.stat at the previous sweep.
    cpu_stat: HashMap<PathBuf, (u64, u64)>,
    /// The user and system CPU seconds of each process at the previous sweep.
    cpu_times: HashMap<u32, (f64, f64)>,
    /// The user and system CPU seconds of each process set so far.
    cpu_totals: HashMap<Tree, (f64, f64)>,
    swept_at: Option<Instant>,
}

/// CPU times between the previous sweep and this one.
struct CpuTimes<'a> {
    previous: &'a HashMap<u32, (f64, f64)>,
    next: HashMap<u32, (f64, f64)>,
    totals: &'a HashMap<Tree, (f64, f64)>,
    next_totals: HashMap<Tree, (f64, f64)>,
    /// Seconds since the previous sweep; 0 on the first.
    elapsed: f64,
}

/// A set of processes whose readings are summed.
#[derive(Clone, PartialEq, Eq, Hash)]
enum Tree {
    /// A monitored process, with or without its descendants.
    Process { pid: u32, descendants: bool },
    /// The wandb processes and their direct children.
    Wandb(Vec<u32>),
}

impl Tree {
    fn pids(&self, children: &HashMap<Pid, Vec<Pid>>) -> Vec<Pid> {
        match self {
            Tree::Process {
                pid,
                descendants: false,
            } => vec![Pid::from_u32(*pid)],
            Tree::Process {
                pid,
                descendants: true,
            } => descendants(children, Pid::from_u32(*pid)),
            Tree::Wandb(pids) => pids
                .iter()
                .flat_map(|pid| {
                    let pid = Pid::from_u32(*pid);
                    std::iter::once(pid).chain(children.get(&pid).into_iter().flatten().copied())
                })
                .collect(),
        }
    }
}

#[derive(Default)]
struct TreeReading {
    /// Whether the first process of the set exists.
    root: bool,
    rss: u64,
    /// CPU use since the previous sweep in percent of one core.
    cpu: f64,
    /// User and system CPU seconds since the previous sweep, when the
    /// platform reports them for some process of the set.
    cpu_split: Option<(f64, f64)>,
    /// The same, counting a process the previous sweep did not read from
    /// its start.
    cpu_used: Option<(f64, f64)>,
    threads: u64,
}

/// The cgroup v2 limits that apply to a process.
struct Cgroup {
    dir: PathBuf,
    /// The finite memory.max, if any.
    memory_limit: Option<u64>,
    /// The CPUs the process may use; 0 when nothing limits them.
    cpu_limit: f64,
    /// Whether cpu.max sets a quota, which is what throttles.
    cpu_quota: bool,
}

impl Host {
    pub fn new() -> Self {
        // Reading /proc/<pid>/stat on demand beats keeping half the fd limit open.
        sysinfo::set_open_files_limit(0);
        let mut system = System::new();
        // Taking the per-core usage baseline here gives the first sweep that
        // asks for host details a real reading instead of zeros.
        system.refresh_cpu_list(CpuRefreshKind::nothing().with_cpu_usage());
        let cpus = (
            System::physical_core_count().unwrap_or(0) as u32,
            system.cpus().len() as u32,
        );
        let (sockets, package_of) =
            cpu_packages(Path::new("/sys/devices/system/cpu"), &system, cpus);
        Self {
            cpus,
            sockets,
            package_of,
            state: Mutex::new(State {
                system,
                ..Default::default()
            }),
        }
    }

    /// Reads the host once and each scope's processes, cgroup and disks once.
    pub fn sweep(&self, scopes: &[Scope]) -> Sample {
        let mut state = self.state.lock().unwrap_or_else(|e| e.into_inner());
        let State {
            system,
            disks,
            networks,
            seen,
            cgroups,
            cpu_stat,
            cpu_times,
            cpu_totals,
            swept_at,
        } = &mut *state;
        let now = Instant::now();
        let mut times = CpuTimes {
            previous: cpu_times,
            next: HashMap::new(),
            totals: cpu_totals,
            next_totals: HashMap::new(),
            elapsed: swept_at.map_or(0.0, |at| now.duration_since(at).as_secs_f64()),
        };
        let (physical, logical) = self.cpus;
        let host_details = scopes.iter().any(|scope| scope.host_details);
        // The Apple collector reports swap on Apple Silicon.
        let swap = host_details && !cfg!(all(target_os = "macos", target_arch = "aarch64"));

        refresh(system, disks, networks, host_details, swap);
        let total = system.total_memory();
        let available = available_memory().unwrap_or_else(|| system.available_memory());
        let children = children(system);

        let mut sample = Sample {
            counters: network_counters(networks),
            processes: if host_details {
                processes(system)
            } else {
                Vec::new()
            },
            ..Default::default()
        };
        sample
            .record
            .host
            .get_or_insert_with(HostMetrics::default)
            .cpu
            .get_or_insert_with(CpuMetrics::default)
            .sockets = self.sockets.clone();
        for (index, (user, system)) in read_socket_times(&self.package_of) {
            sample.counters.push((Field::CpuSocketUser(index), user));
            sample
                .counters
                .push((Field::CpuSocketSystem(index), system));
        }
        let details = if host_details {
            host_details_metrics(system, swap)
        } else {
            HostMetrics::default()
        };
        let mut next_cgroups = HashMap::new();
        let mut next_cpu_stat = HashMap::new();
        let mut trees: HashMap<Tree, TreeReading> = HashMap::new();

        for scope in scopes {
            let mut readings = Readings::default();
            let cgroup_pid = if scope.pid > 0 {
                scope.pid
            } else {
                std::process::id()
            };
            let cgroup = (!scope.disable_cgroup)
                .then(|| {
                    next_cgroups
                        .entry(cgroup_pid)
                        .or_insert_with(|| {
                            cgroups.remove(&cgroup_pid).unwrap_or_else(|| {
                                detect_cgroup(Path::new("/proc"), cgroup_pid, logical)
                            })
                        })
                        .as_ref()
                })
                .flatten();

            let denominator = memory_readings(cgroup, total, available, &mut readings);
            let capacity = cgroup
                .map(|cgroup| cgroup.cpu_limit)
                .filter(|limit| *limit > 0.0)
                .or((physical > 0).then_some(physical as f64));
            if let Some(cgroup) = cgroup {
                cgroup_readings(cgroup, cpu_stat, &mut next_cpu_stat, &mut readings);
                if scope.pid > 0 && cgroup.cpu_limit > 0.0 {
                    readings
                        .record
                        .process
                        .get_or_insert_with(ProcessMetrics::default)
                        .cpu_limit = Some(cgroup.cpu_limit);
                }
            }
            process_readings(
                scope,
                system,
                &children,
                &mut trees,
                &mut times,
                seen,
                denominator,
                capacity,
                &mut readings,
            );
            disk_readings(scope, disks, &mut readings);

            if scope.host_details {
                metrics::merge(
                    &mut readings.record,
                    &SystemMetricsSample {
                        host: Some(details.clone()),
                        ..Default::default()
                    },
                );
            }

            sample.scoped.insert(scope.clone(), readings);
        }

        *seen = trees.into_keys().collect();
        *cgroups = next_cgroups;
        *cpu_stat = next_cpu_stat;
        let CpuTimes {
            next, next_totals, ..
        } = times;
        *cpu_times = next;
        *cpu_totals = next_totals;
        *swept_at = Some(now);
        sample
    }

    /// Adds the memory size, CPU counts and the size and usage of the file
    /// systems at `disk_paths` to `metadata`.
    fn probe_host(&self, disk_paths: &[String], metadata: &mut EnvironmentRecord) {
        let mut state = self.state.lock().unwrap_or_else(|e| e.into_inner());
        state
            .system
            .refresh_memory_specifics(MemoryRefreshKind::nothing().with_ram());
        #[cfg(not(unix))]
        state
            .disks
            .refresh_specifics(true, DiskRefreshKind::nothing().with_storage());
        metadata.memory = Some(MemoryInfo {
            total: state.system.total_memory(),
        });
        (metadata.cpu_count, metadata.cpu_count_logical) = self.cpus;
        for path in disk_paths {
            if let Some(usage) = usage(&state.disks, path) {
                metadata.disk.insert(
                    path.clone(),
                    DiskInfo {
                        total: usage.total,
                        used: usage.used,
                    },
                );
            }
        }
    }
}

#[async_trait::async_trait]
impl Collector for Host {
    async fn collect_metrics(
        &self,
        scopes: &[Scope],
    ) -> Result<Sample, Box<dyn std::error::Error>> {
        if scopes.is_empty() {
            return Ok(Sample::default());
        }
        Ok(tokio::task::block_in_place(|| self.sweep(scopes)))
    }

    /// The CPU model, such as "Apple M4 Max".
    async fn collect_metadata(&self) -> EnvironmentRecord {
        let state = self.state.lock().unwrap_or_else(|e| e.into_inner());
        let model = state.system.cpus().first().map(|cpu| cpu.brand().trim());
        EnvironmentRecord {
            cpu: model
                .filter(|model| !model.is_empty())
                .map(|model| CpuInfo {
                    model: model.to_string(),
                    ..Default::default()
                }),
            ..Default::default()
        }
    }

    async fn probe(&self, request: &GetMetadataRequest, metadata: &mut EnvironmentRecord) {
        self.probe_host(&request.disk_paths, metadata);
    }
}

// ===== One sweep, step by step =====

/// Refreshes what sysinfo caches: memory (and swap when asked), every
/// process, the disks and the network interfaces.
fn refresh(
    system: &mut System,
    disks: &mut Disks,
    networks: &mut Networks,
    host_details: bool,
    swap: bool,
) {
    let mut memory = MemoryRefreshKind::nothing().with_ram();
    if swap {
        memory = memory.with_swap();
    }
    system.refresh_memory_specifics(memory);
    // Before the processes: their refresh starts sysinfo's 200 ms cool-down
    // on the CPU totals, which would skip the per-core update.
    if host_details {
        system.refresh_cpu_usage();
    }
    system.refresh_processes_specifics(
        ProcessesToUpdate::All,
        true,
        ProcessRefreshKind::nothing()
            .with_cpu()
            .with_memory()
            .without_tasks(),
    );
    let mut disk_kind = DiskRefreshKind::nothing().with_io_usage();
    // Unix reads usage with statfs on the requested paths alone. Storage
    // makes sysinfo stat every mount, and one that stopped responding
    // blocks the thread for good.
    if cfg!(not(unix)) {
        disk_kind = disk_kind.with_storage();
    }
    disks.refresh_specifics(true, disk_kind);
    networks.refresh(true);
}

fn host_memory(readings: &mut Readings) -> &mut MemoryMetrics {
    readings
        .record
        .host
        .get_or_insert_with(HostMetrics::default)
        .memory
        .get_or_insert_with(MemoryMetrics::default)
}

/// Reports the used and available memory against the cgroup's
/// memory limit when it has one, else against the host, and returns the
/// denominator for the process memory percent.
fn memory_readings(
    cgroup: Option<&Cgroup>,
    total: u64,
    available: u64,
    readings: &mut Readings,
) -> u64 {
    let cgroup_memory = cgroup.and_then(|cgroup| {
        let limit = cgroup.memory_limit?;
        let current = read_u64(&cgroup.dir.join("memory.current"))?;
        Some((current, limit))
    });
    match cgroup_memory {
        Some((current, limit)) => {
            *host_memory(readings) = MemoryMetrics {
                used_ratio: Some(current as f64 / limit as f64),
                available_bytes: Some(limit.saturating_sub(current)),
            };
            limit
        }
        None => {
            *host_memory(readings) = MemoryMetrics {
                used_ratio: Some(total.saturating_sub(available) as f64 / total as f64),
                available_bytes: Some(available),
            };
            total
        }
    }
}

/// Reports the cgroup's CPU throttling since the previous sweep and its OOM
/// kills.
fn cgroup_readings(
    cgroup: &Cgroup,
    cpu_stat: &HashMap<PathBuf, (u64, u64)>,
    next_cpu_stat: &mut HashMap<PathBuf, (u64, u64)>,
    readings: &mut Readings,
) {
    if cgroup.cpu_quota {
        let path = cgroup.dir.join("cpu.stat");
        if let Some(values) = read_key_values(&path)
            && let (Some(&periods), Some(&throttled)) =
                (values.get("nr_periods"), values.get("nr_throttled"))
        {
            if let Some(&(last_periods, last_throttled)) = cpu_stat.get(&path)
                && periods > last_periods
                && throttled >= last_throttled
            {
                readings.average(
                    Field::ProcessCgroupCpuThrottled,
                    (throttled - last_throttled) as f64 / (periods - last_periods) as f64,
                );
            }
            next_cpu_stat.insert(path, (periods, throttled));
        }
    }
    if let Some(kills) = read_key_values(&cgroup.dir.join("memory.events"))
        .and_then(|values| values.get("oom_kill").copied())
    {
        readings.counter(Field::ProcessCgroupOomKills, kills as f64);
    }
}

/// Reports the monitored process, with its descendants when asked, and the
/// wandb processes with their children. CPU use is divided by `capacity`.
#[allow(clippy::too_many_arguments)]
fn process_readings(
    scope: &Scope,
    system: &System,
    children: &HashMap<Pid, Vec<Pid>>,
    trees: &mut HashMap<Tree, TreeReading>,
    times: &mut CpuTimes,
    seen: &HashSet<Tree>,
    denominator: u64,
    capacity: Option<f64>,
    readings: &mut Readings,
) {
    // Busy cores over the capacity.
    let ratio = |cores: f64| capacity.map_or(cores, |capacity| cores / capacity);
    let elapsed = times.elapsed;
    let cpu = |readings: &mut Readings, reading: &TreeReading, fields: [Field; 3]| {
        let [total, user, system] = fields;
        readings.average(total, ratio(reading.cpu / 100.0));
        if let Some((user_s, system_s)) = reading.cpu_split
            && elapsed > 0.0
        {
            readings.average(user, ratio(user_s / elapsed));
            readings.average(system, ratio(system_s / elapsed));
        }
    };
    if scope.pid > 0 {
        readings.pids = descendants(children, Pid::from_u32(scope.pid))
            .into_iter()
            .map(Pid::as_u32)
            .collect();
        let tree = Tree::Process {
            pid: scope.pid,
            descendants: scope.track_process_tree,
        };
        let reading = trees
            .entry(tree.clone())
            .or_insert_with(|| read_tree(system, &tree.pids(children), times));
        if reading.root {
            let process = readings
                .record
                .process
                .get_or_insert_with(ProcessMetrics::default);
            process.rss_bytes = Some(reading.rss);
            process.memory_ratio = Some(reading.rss as f64 / denominator as f64);
            if reading.threads > 0 {
                process.threads = Some(reading.threads as u32);
            }
            if let Some((user, system)) = reading.cpu_used {
                let (user, system) = *times.next_totals.entry(tree.clone()).or_insert_with(|| {
                    let (total_user, total_system) =
                        times.totals.get(&tree).copied().unwrap_or_default();
                    (total_user + user, total_system + system)
                });
                readings.counter(Field::ProcessCpuUserTime, user);
                readings.counter(Field::ProcessCpuSystemTime, system);
            }
            if seen.contains(&tree) {
                let fields = [
                    Field::ProcessCpu,
                    Field::ProcessCpuUser,
                    Field::ProcessCpuSystem,
                ];
                cpu(readings, reading, fields);
            }
        } else {
            skip("process");
        }
    }

    if !scope.wandb_pids.is_empty() {
        let tree = Tree::Wandb(scope.wandb_pids.clone());
        let reading = trees
            .entry(tree.clone())
            .or_insert_with(|| read_tree(system, &tree.pids(children), times));
        readings
            .record
            .sdk
            .get_or_insert_with(SdkMetrics::default)
            .rss_bytes = Some(reading.rss);
        if seen.contains(&tree) {
            cpu(
                readings,
                reading,
                [Field::SdkCpu, Field::SdkCpuUser, Field::SdkCpuSystem],
            );
        }
    }
}

/// Reports the usage of each requested path and the bytes read and written
/// by the devices behind them.
fn disk_readings(scope: &Scope, disks: &Disks, readings: &mut Readings) {
    let mut devices = BTreeMap::new();
    for path in &scope.disk_paths {
        match usage(disks, path) {
            Some(usage) => {
                readings
                    .record
                    .host
                    .get_or_insert_with(HostMetrics::default)
                    .disk_usage
                    .push(DiskUsageMetrics {
                        path: path.clone(),
                        used_ratio: Some(usage.used_ratio()),
                        used_bytes: Some(usage.used),
                    });
            }
            None => skip("disk usage"),
        }
        // Every file system on the way to the path, as gopsutil did.
        for disk in disks_holding(disks, path) {
            let name = disk.name().to_string_lossy();
            if cfg!(target_os = "linux") && name == "/dev/root" {
                // The kernel's name for the root device, which has no
                // entry under /sys/block; cloud images mount / this way.
                if let Some(root) = root_device(disk.mount_point())
                    && let Some(&io) = block_devices().get(&root)
                {
                    devices.insert(root, io);
                }
            } else if cfg!(target_os = "linux")
                && (!name.starts_with("/dev/") || !Path::new(&*name).exists())
            {
                // No block device behind it, as with a container's
                // overlay root: watch every real device instead.
                devices.extend(block_devices());
            } else {
                let io = disk.usage();
                devices.insert(device(disk), (io.total_read_bytes, io.total_written_bytes));
            }
        }
    }
    for (device, (read, written)) in devices {
        readings.counter(Field::DiskRead(device.clone()), read as f64);
        readings.counter(Field::DiskWrite(device), written as f64);
    }
}

// ===== Host details =====

/// The host-wide readings wandb leet symon shows: the use of every core
/// since the previous sweep, the load averages, uptime, swap when `swap`
/// and, on Linux, the CPU temperature.
fn host_details_metrics(system: &System, swap: bool) -> HostMetrics {
    #[cfg(target_os = "linux")]
    let temperature_c = {
        let components = sysinfo::Components::new_with_refreshed_list();
        let sensors = components
            .list()
            .iter()
            .filter_map(|component| Some((component.label(), component.temperature()?)));
        cpu_temperature(sensors).or_else(thermal_zone_temperature)
    };
    #[cfg(not(target_os = "linux"))]
    let temperature_c = None;
    let cores = system
        .cpus()
        .iter()
        .enumerate()
        .map(|(i, cpu)| CpuCoreMetrics {
            index: i as u32,
            utilization_ratio: Some(f64::from(cpu.cpu_usage()) / 100.0),
        })
        .collect();
    let mut details = HostMetrics {
        cpu: Some(CpuMetrics {
            cores,
            temperature_c,
            ..Default::default()
        }),
        uptime_s: Some(System::uptime() as f64),
        ..Default::default()
    };
    // sysinfo has no load average on Windows.
    if !cfg!(target_os = "windows") {
        let load = System::load_average();
        details.load = Some(LoadMetrics {
            one_minute: Some(load.one),
            five_minutes: Some(load.five),
            fifteen_minutes: Some(load.fifteen),
        });
    }
    if swap {
        let (used, total) = (system.used_swap(), system.total_swap());
        let ratio = if total > 0 {
            used as f64 / total as f64
        } else {
            0.0
        };
        details.swap = Some(SwapMetrics {
            used_bytes: Some(used),
            used_ratio: Some(ratio),
        });
    }
    details
}

/// hwmon sensors that read the CPU temperature, by the lowercased label
/// with spaces as underscores, most representative first: the package or
/// die, then Tctl, then the individual cores or dies.
#[cfg(any(target_os = "linux", test))]
const CPU_SENSORS: [&[&str]; 3] = [
    &["coretemp_package_id_", "k10temp_tdie", "zenpower_tdie"],
    &["k10temp_tctl", "zenpower_tctl"],
    &["coretemp_core_", "k10temp_tccd", "zenpower_tccd"],
];

/// The mean of the most representative CPU temperature sensors among the
/// `(label, celsius)` readings. Readings at or below 0 or above 150 are
/// skipped: hwmon reports such values for absent or broken sensors.
#[cfg(any(target_os = "linux", test))]
fn cpu_temperature<'a>(sensors: impl Iterator<Item = (&'a str, f32)>) -> Option<f64> {
    let sensors: Vec<(String, f64)> = sensors
        .filter(|(_, temp)| *temp > 0.0 && *temp <= 150.0)
        .map(|(label, temp)| (label.to_lowercase().replace(' ', "_"), f64::from(temp)))
        .collect();
    CPU_SENSORS.iter().find_map(|prefixes| {
        let temps: Vec<f64> = sensors
            .iter()
            .filter(|(label, _)| prefixes.iter().any(|prefix| label.starts_with(prefix)))
            .map(|(_, temp)| *temp)
            .collect();
        (!temps.is_empty()).then(|| temps.iter().sum::<f64>() / temps.len() as f64)
    })
}

/// The mean of the SoC thermal zones that read the CPU, for boards without
/// hwmon CPU sensors.
#[cfg(target_os = "linux")]
fn thermal_zone_temperature() -> Option<f64> {
    const CPU_ZONES: [&str; 4] = ["cpu_thermal", "cpu-thermal", "x86_pkg_temp", "soc_thermal"];
    let temps: Vec<f64> = fs::read_dir("/sys/class/thermal")
        .ok()?
        .flatten()
        .map(|zone| zone.path())
        .filter(|zone| {
            fs::read_to_string(zone.join("type")).is_ok_and(|kind| CPU_ZONES.contains(&kind.trim()))
        })
        .filter_map(|zone| {
            fs::read_to_string(zone.join("temp"))
                .ok()?
                .trim()
                .parse::<f64>()
                .ok()
        })
        .map(|millidegrees| millidegrees / 1000.0)
        .filter(|temp| *temp > 0.0 && *temp <= 150.0)
        .collect();
    (!temps.is_empty()).then(|| temps.iter().sum::<f64>() / temps.len() as f64)
}

/// Every process whose memory the user can read. A process seen for the
/// first time has no CPU share yet.
fn processes(system: &System) -> Vec<ProcessStats> {
    system
        .processes()
        .values()
        .filter(|process| process.memory() > 0)
        .map(|process| ProcessStats {
            pid: process.pid().as_u32() as i32,
            parent_pid: process.parent().map_or(0, |pid| pid.as_u32() as i32),
            name: process.name().to_string_lossy().into_owned(),
            cpu_percent: f64::from(process.cpu_usage()),
            rss_bytes: process.memory(),
        })
        .collect()
}

/// Logs once that a family of metrics cannot be read.
fn skip(family: &'static str) {
    static LOGGED: Mutex<Vec<&'static str>> = Mutex::new(Vec::new());
    let mut logged = LOGGED.lock().unwrap_or_else(|e| e.into_inner());
    if !logged.contains(&family) {
        logged.push(family);
        warn!("{family} metrics are unavailable on this host");
    }
}

// ===== Memory =====

/// Fresh VM statistics and the number of bytes per page.
#[cfg(target_os = "macos")]
#[allow(deprecated)] // libc points at the mach2 crate for mach_host_self
pub(crate) fn vm_statistics() -> Option<(libc::vm_statistics64, u64)> {
    use std::sync::LazyLock;

    // SAFETY: mach_host_self takes no arguments. Keep one send right for the
    // life of the process, since each call acquires another reference.
    static HOST: LazyLock<libc::mach_port_t> = LazyLock::new(|| unsafe { libc::mach_host_self() });

    // SAFETY: All fields are integers. An older kernel can return success
    // after writing only the prefix of the struct it knows about.
    let mut stats = unsafe { std::mem::zeroed::<libc::vm_statistics64>() };
    let mut count = libc::HOST_VM_INFO64_COUNT;
    // SAFETY: `count` is the capacity of `stats` in integer_t units.
    let status = unsafe {
        libc::host_statistics64(
            *HOST,
            libc::HOST_VM_INFO64,
            (&raw mut stats).cast(),
            &mut count,
        )
    };
    // SAFETY: libSystem initializes the page size before main.
    (status == libc::KERN_SUCCESS).then_some((stats, unsafe { libc::vm_page_size } as u64))
}

/// The free and inactive pages, which is what gopsutil counted as available
/// memory on macOS. sysinfo's available figure includes the active pages.
#[cfg(target_os = "macos")]
fn available_memory() -> Option<u64> {
    let (stats, page) = vm_statistics()?;
    Some((u64::from(stats.free_count) + u64::from(stats.inactive_count)) * page)
}

#[cfg(not(target_os = "macos"))]
fn available_memory() -> Option<u64> {
    None
}

// ===== Processes =====

/// The children of every process, from the parent each one reports.
fn children(system: &System) -> HashMap<Pid, Vec<Pid>> {
    let mut children: HashMap<Pid, Vec<Pid>> = HashMap::new();
    for (pid, process) in system.processes() {
        if let Some(parent) = process.parent() {
            children.entry(parent).or_default().push(*pid);
        }
    }
    children
}

/// A process and all of its descendants.
fn descendants(children: &HashMap<Pid, Vec<Pid>>, root: Pid) -> Vec<Pid> {
    let mut pids = vec![root];
    let mut i = 0;
    while i < pids.len() {
        for child in children.get(&pids[i]).into_iter().flatten() {
            if !pids.contains(child) {
                pids.push(*child);
            }
        }
        i += 1;
    }
    pids
}

fn read_tree(system: &System, pids: &[Pid], times: &mut CpuTimes) -> TreeReading {
    let mut reading = TreeReading::default();
    for (i, pid) in pids.iter().enumerate() {
        let Some(process) = system.process(*pid) else {
            continue;
        };
        reading.root |= i == 0;
        reading.rss += process.memory();
        reading.cpu += f64::from(process.cpu_usage());
        let Some(stat) = proc_stat(pid.as_u32()) else {
            continue;
        };
        reading.threads += stat.threads;
        let now = (stat.user_s, stat.system_s);
        times.next.insert(pid.as_u32(), now);
        let previous = times.previous.get(&pid.as_u32()).copied();
        if let Some((user_s, system_s)) = previous {
            let (user, system) = reading.cpu_split.get_or_insert((0.0, 0.0));
            *user += (now.0 - user_s).max(0.0);
            *system += (now.1 - system_s).max(0.0);
        }
        let (user_s, system_s) = previous.unwrap_or_default();
        let (user, system) = reading.cpu_used.get_or_insert((0.0, 0.0));
        *user += (now.0 - user_s).max(0.0);
        *system += (now.1 - system_s).max(0.0);
    }
    reading
}

/// A process's thread count and CPU seconds in user and system mode, where
/// the platform has a cheap way to read them.
struct ProcStat {
    threads: u64,
    user_s: f64,
    system_s: f64,
}

/// The kernel's clock ticks per second, the unit of /proc CPU times.
#[cfg(target_os = "linux")]
fn clock_ticks() -> f64 {
    use std::sync::OnceLock;
    static TICKS: OnceLock<f64> = OnceLock::new();
    *TICKS.get_or_init(|| {
        nix::unistd::sysconf(nix::unistd::SysconfVar::CLK_TCK)
            .ok()
            .flatten()
            .map_or(100.0, |ticks| ticks as f64)
    })
}

#[cfg(target_os = "linux")]
fn proc_stat(pid: u32) -> Option<ProcStat> {
    let stat = fs::read(format!("/proc/{pid}/stat")).ok()?;
    parse_proc_stat(&stat, clock_ticks())
}

#[cfg(any(target_os = "linux", test))]
fn parse_proc_stat(stat: &[u8], ticks: f64) -> Option<ProcStat> {
    // The command can contain ')' and arbitrary bytes. Only the fields
    // after its closing parenthesis are guaranteed to be ASCII.
    let end = stat.iter().rposition(|&b| b == b')')?;
    let mut fields = std::str::from_utf8(&stat[end + 1..])
        .ok()?
        .split_ascii_whitespace();
    // Start at state (3), then read utime (14), stime (15) and num_threads (20).
    Some(ProcStat {
        user_s: fields.nth(11)?.parse::<u64>().ok()? as f64 / ticks,
        system_s: fields.next()?.parse::<u64>().ok()? as f64 / ticks,
        threads: fields.nth(4)?.parse().ok()?,
    })
}

#[cfg(target_os = "macos")]
#[allow(deprecated)] // libc's mach_timebase_info points at the mach2 crate.
fn proc_stat(pid: u32) -> Option<ProcStat> {
    use std::sync::OnceLock;
    // proc_taskinfo times are in Mach absolute time units.
    static NANOS_PER_TICK: OnceLock<f64> = OnceLock::new();
    let nanos_per_tick = *NANOS_PER_TICK.get_or_init(|| {
        let mut timebase = libc::mach_timebase_info { numer: 0, denom: 0 };
        // SAFETY: mach_timebase_info only writes the struct it is given.
        let ok = unsafe { libc::mach_timebase_info(&mut timebase) } == 0;
        if ok && timebase.denom > 0 {
            f64::from(timebase.numer) / f64::from(timebase.denom)
        } else {
            1.0
        }
    });

    let mut info = std::mem::MaybeUninit::<libc::proc_taskinfo>::uninit();
    let size = std::mem::size_of::<libc::proc_taskinfo>() as libc::c_int;
    // SAFETY: proc_pidinfo writes at most `size` bytes into `info` and
    // returns how many it wrote; `info` is only read when it was filled.
    let written = unsafe {
        libc::proc_pidinfo(
            pid as libc::c_int,
            libc::PROC_PIDTASKINFO,
            0,
            info.as_mut_ptr().cast(),
            size,
        )
    };
    if written != size {
        return None;
    }
    // SAFETY: proc_pidinfo filled `info`.
    let info = unsafe { info.assume_init() };
    let seconds = |ticks: u64| ticks as f64 * nanos_per_tick / 1e9;
    Some(ProcStat {
        threads: info.pti_threadnum as u64,
        user_s: seconds(info.pti_total_user),
        system_s: seconds(info.pti_total_system),
    })
}

#[cfg(not(any(target_os = "linux", target_os = "macos")))]
fn proc_stat(_pid: u32) -> Option<ProcStat> {
    None
}

// ===== CPU packages =====

/// The identity of each CPU package and the package of each logical CPU.
/// Linux reads the topology from `sysfs`; elsewhere, or without it, the host
/// is one package.
fn cpu_packages(
    sysfs: &Path,
    system: &System,
    (physical, logical): (u32, u32),
) -> (Vec<CpuSocketMetrics>, HashMap<u32, u32>) {
    let model = |cpu: Option<u32>| {
        let name = cpu.map(|cpu| format!("cpu{cpu}"));
        let cpus = system.cpus();
        cpus.iter()
            .find(|c| Some(c.name()) == name.as_deref())
            .or(cpus.first())
            .map_or_else(String::new, |c| c.brand().trim().to_string())
    };
    let mut package_of = HashMap::new();
    // Each package's core ids and logical CPUs.
    let mut packages: BTreeMap<u32, (HashSet<u32>, Vec<u32>)> = BTreeMap::new();
    if cfg!(any(target_os = "linux", test)) {
        for entry in fs::read_dir(sysfs).into_iter().flatten().flatten() {
            let name = entry.file_name();
            let Some(cpu) = name
                .to_str()
                .and_then(|name| name.strip_prefix("cpu"))
                .and_then(|n| n.parse::<u32>().ok())
            else {
                continue;
            };
            let topology = entry.path().join("topology");
            let Some(package) = read_u64(&topology.join("physical_package_id")) else {
                continue;
            };
            let core = read_u64(&topology.join("core_id")).unwrap_or(u64::from(cpu));
            package_of.insert(cpu, package as u32);
            let (cores, cpus) = packages.entry(package as u32).or_default();
            cores.insert(core as u32);
            cpus.push(cpu);
        }
    }
    if packages.is_empty() {
        let socket = CpuSocketMetrics {
            index: 0,
            model: model(None),
            physical_cores: (physical > 0).then_some(physical),
            logical_cpus: (logical > 0).then_some(logical),
            ..Default::default()
        };
        return (vec![socket], package_of);
    }
    let sockets = packages
        .into_iter()
        .map(|(index, (cores, cpus))| CpuSocketMetrics {
            index,
            model: model(cpus.iter().min().copied()),
            physical_cores: Some(cores.len() as u32),
            logical_cpus: Some(cpus.len() as u32),
            ..Default::default()
        })
        .collect();
    (sockets, package_of)
}

#[cfg(target_os = "linux")]
fn read_socket_times(package_of: &HashMap<u32, u32>) -> BTreeMap<u32, (f64, f64)> {
    if package_of.is_empty() {
        return BTreeMap::new();
    }
    fs::read_to_string("/proc/stat")
        .map(|stat| socket_times(&stat, package_of, clock_ticks()))
        .unwrap_or_default()
}

#[cfg(not(target_os = "linux"))]
fn read_socket_times(_package_of: &HashMap<u32, u32>) -> BTreeMap<u32, (f64, f64)> {
    BTreeMap::new()
}

/// The user and system CPU seconds of each package, summed over the cpuN
/// lines of /proc/stat. User includes nice; system includes irq and softirq.
#[cfg(any(target_os = "linux", test))]
fn socket_times(
    stat: &str,
    package_of: &HashMap<u32, u32>,
    ticks: f64,
) -> BTreeMap<u32, (f64, f64)> {
    let mut times = BTreeMap::new();
    for line in stat.lines() {
        let mut fields = line.split_whitespace();
        let Some(&package) = fields
            .next()
            .and_then(|name| name.strip_prefix("cpu"))
            .and_then(|n| n.parse::<u32>().ok())
            .and_then(|cpu| package_of.get(&cpu))
        else {
            continue;
        };
        let values: Vec<u64> = fields.take(7).filter_map(|f| f.parse().ok()).collect();
        let [user, nice, system, _idle, _iowait, irq, softirq] = values[..] else {
            continue;
        };
        let (user_s, system_s) = times.entry(package).or_insert((0.0, 0.0));
        *user_s += (user + nice) as f64 / ticks;
        *system_s += (system + irq + softirq) as f64 / ticks;
    }
    times
}

// ===== cgroup v2 =====

/// The limits of the leaf cgroup that holds `pid`, or None when neither its
/// memory nor its CPUs are limited.
fn detect_cgroup(proc_root: &Path, pid: u32, logical_cpus: u32) -> Option<Cgroup> {
    let pid_dir = proc_root.join(pid.to_string());
    let cgroup_path = fs::read_to_string(pid_dir.join("cgroup"))
        .ok()?
        .lines()
        .find_map(|line| {
            let mut parts = line.splitn(3, ':');
            let (_, controllers, path) = (parts.next()?, parts.next()?, parts.next()?);
            controllers.is_empty().then(|| path.to_string())
        })?;
    let mountinfo = fs::read_to_string(pid_dir.join("mountinfo")).ok()?;
    let (root, mount_point) = mountinfo.lines().find_map(|line| {
        let (mount, filesystem) = line.split_once(" - ")?;
        let mut fields = mount.split_whitespace().skip(3);
        let (root, mount_point) = (fields.next()?, fields.next()?);
        filesystem
            .starts_with("cgroup2 ")
            .then_some((root, mount_point))
    })?;
    let dir = cgroup_dir(root, mount_point, &cgroup_path);

    let memory_limit = read_u64(&dir.join("memory.max")).filter(|limit| *limit > 0);
    let quota = cpu_quota_limit(&dir);
    let allowed = cpus_allowed(&pid_dir.join("status"))
        .filter(|allowed| *allowed > 0 && (logical_cpus == 0 || *allowed < logical_cpus))
        .map_or(0.0, |allowed| allowed as f64);
    let cpu_limit = match (quota > 0.0, allowed > 0.0) {
        (true, true) => quota.min(allowed),
        (true, false) => quota,
        (false, _) => allowed,
    };
    if memory_limit.is_none() && cpu_limit <= 0.0 {
        return None;
    }
    Some(Cgroup {
        dir,
        memory_limit,
        cpu_limit,
        cpu_quota: quota > 0.0,
    })
}

/// The directory of `cgroup_path` under a cgroup2 mount of `root`, which may
/// be a bind mount of a subtree of the hierarchy.
fn cgroup_dir(root: &str, mount_point: &str, cgroup_path: &str) -> PathBuf {
    let root = root.trim_end_matches('/');
    let mut rel = cgroup_path.trim_end_matches('/');
    if !root.is_empty() {
        if rel == root {
            rel = "";
        } else if let Some(stripped) = rel.strip_prefix(root)
            && stripped.starts_with('/')
        {
            rel = stripped;
        }
    }
    Path::new(mount_point).join(rel.trim_start_matches('/'))
}

/// The CPUs cpu.max grants, quota over period, or 0 without a quota.
fn cpu_quota_limit(dir: &Path) -> f64 {
    let Ok(text) = fs::read_to_string(dir.join("cpu.max")) else {
        return 0.0;
    };
    let fields: Vec<&str> = text.split_whitespace().collect();
    let [quota, period] = fields[..] else {
        return 0.0;
    };
    match (quota.parse::<u64>(), period.parse::<u64>()) {
        (Ok(quota), Ok(period)) if quota > 0 && period > 0 => quota as f64 / period as f64,
        _ => 0.0,
    }
}

/// The number of CPUs in the Cpus_allowed_list of a status file.
fn cpus_allowed(status: &Path) -> Option<u32> {
    let text = fs::read_to_string(status).ok()?;
    let list = text
        .lines()
        .find_map(|line| line.strip_prefix("Cpus_allowed_list:"))?;
    let mut count = 0;
    for range in list.split(',') {
        let range = range.trim();
        count += match range.split_once('-') {
            Some((start, end)) => {
                let (start, end) = (start.parse::<u32>().ok()?, end.parse::<u32>().ok()?);
                end.saturating_sub(start) + 1
            }
            None => u32::from(!range.is_empty()),
        };
    }
    Some(count)
}

/// A cgroup file holding one number, or None when it holds `max`.
fn read_u64(path: &Path) -> Option<u64> {
    fs::read_to_string(path).ok()?.trim().parse().ok()
}

/// A cgroup file of `key value` lines, such as cpu.stat or memory.events.
fn read_key_values(path: &Path) -> Option<HashMap<String, u64>> {
    let text = fs::read_to_string(path).ok()?;
    Some(
        text.lines()
            .filter_map(|line| {
                let (key, value) = line.split_once(' ')?;
                Some((key.to_string(), value.trim().parse().ok()?))
            })
            .collect(),
    )
}

// ===== Network =====

/// Bytes sent and received over the interfaces that are not loopback and
/// not enslaved to a bond, bridge or team master, which reports them.
fn network_counters(networks: &Networks) -> Vec<(Field, f64)> {
    let (mut sent, mut recv) = (0u64, 0u64);
    for (name, data) in networks.list() {
        if name.starts_with("lo")
            || Path::new("/sys/class/net")
                .join(name)
                .join("master")
                .exists()
        {
            continue;
        }
        sent += data.total_transmitted();
        recv += data.total_received();
    }
    let mut counters = vec![
        (Field::NetworkSent, sent as f64),
        (Field::NetworkRecv, recv as f64),
    ];
    if let Some(retransmits) = tcp_retransmits() {
        counters.push((Field::NetworkTcpRetransmits, retransmits as f64));
    }
    counters
}

/// The RetransSegs counter of the Tcp line of /proc/net/snmp.
fn tcp_retransmits() -> Option<u64> {
    let text = fs::read_to_string("/proc/net/snmp").ok()?;
    let mut lines = text.lines();
    while let Some(header) = lines.next() {
        let values = lines.next()?;
        let (Some(names), Some(values)) =
            (header.strip_prefix("Tcp:"), values.strip_prefix("Tcp:"))
        else {
            continue;
        };
        let index = names
            .split_whitespace()
            .position(|name| name == "RetransSegs")?;
        return values.split_whitespace().nth(index)?.parse().ok();
    }
    None
}

// ===== Disks =====

struct DiskUsage {
    total: u64,
    used: u64,
    free: u64,
}

impl DiskUsage {
    fn used_ratio(&self) -> f64 {
        match self.used + self.free {
            0 => 0.0,
            capacity => self.used as f64 / capacity as f64,
        }
    }
}

/// The size and usage of the file system holding `path`, as gopsutil
/// reported them: the blocks in use against the blocks a user can still fill.
#[cfg(unix)]
fn usage(_disks: &Disks, path: &str) -> Option<DiskUsage> {
    let stat = nix::sys::statfs::statfs(path).ok()?;
    let block = stat.block_size() as u64;
    let blocks = stat.blocks() as u64;
    Some(DiskUsage {
        total: blocks * block,
        used: blocks.saturating_sub(stat.blocks_free() as u64) * block,
        free: stat.blocks_available() as u64 * block,
    })
}

#[cfg(not(unix))]
fn usage(disks: &Disks, path: &str) -> Option<DiskUsage> {
    let path = canonical(path)?;
    let disk = disks
        .list()
        .iter()
        .filter(|disk| path.starts_with(disk.mount_point()))
        .max_by_key(|disk| disk.mount_point().as_os_str().len())?;
    let (total, free) = (disk.total_space(), disk.available_space());
    Some(DiskUsage {
        total,
        used: total.saturating_sub(free),
        free,
    })
}

/// The disks whose mount points are prefixes of `path`.
fn disks_holding<'a>(disks: &'a Disks, path: &str) -> Vec<&'a Disk> {
    let Some(path) = canonical(path) else {
        return Vec::new();
    };
    disks
        .list()
        .iter()
        .filter(|disk| path.starts_with(disk.mount_point()))
        .collect()
}

/// The canonical form of `path` without the verbatim prefix Windows adds.
fn canonical(path: &str) -> Option<PathBuf> {
    let canonical = fs::canonicalize(path).ok()?;
    let canonical = canonical.to_str()?;
    Some(PathBuf::from(
        canonical.strip_prefix(r"\\?\").unwrap_or(canonical),
    ))
}

/// The device behind a disk: the kernel name of its block device, else
/// its volume name, else its mount point.
fn device(disk: &Disk) -> String {
    let name = disk.name().to_string_lossy();
    if let Some(device) = name.strip_prefix("/dev/") {
        let real = fs::canonicalize(&*name).unwrap_or_else(|_| PathBuf::from(&*name));
        let real = real.to_string_lossy();
        return real.strip_prefix("/dev/").unwrap_or(device).to_string();
    }
    if name.is_empty() {
        return disk.mount_point().to_string_lossy().into_owned();
    }
    name.into_owned()
}

/// Bytes read and written by every real block device, from /proc/diskstats.
#[cfg(target_os = "linux")]
fn block_devices() -> BTreeMap<String, (u64, u64)> {
    const SECTOR: u64 = 512;
    fs::read_to_string("/proc/diskstats")
        .unwrap_or_default()
        .lines()
        .filter_map(|line| {
            let fields: Vec<&str> = line.split_whitespace().collect();
            let name = *fields.get(2)?;
            let pseudo = ["loop", "ram", "zram"].iter().any(|p| name.starts_with(p));
            if pseudo || fields.len() < 14 || fields[3..14].iter().all(|f| *f == "0") {
                return None;
            }
            let read = fields[5].parse::<u64>().ok()? * SECTOR;
            let written = fields[9].parse::<u64>().ok()? * SECTOR;
            Some((name.to_string(), (read, written)))
        })
        .collect()
}

#[cfg(not(target_os = "linux"))]
fn block_devices() -> BTreeMap<String, (u64, u64)> {
    BTreeMap::new()
}

/// The block device mounted at `mount_point`, named by the kernel: its
/// major:minor from mountinfo resolved through /sys/dev/block, as gopsutil
/// did for mounts that /proc/mounts calls /dev/root.
#[cfg(target_os = "linux")]
fn root_device(mount_point: &Path) -> Option<String> {
    let mountinfo = fs::read_to_string("/proc/self/mountinfo").ok()?;
    let id = mountinfo.lines().find_map(|line| {
        let fields: Vec<&str> = line.split_whitespace().collect();
        (Path::new(fields.get(4)?) == mount_point).then(|| fields[2].to_string())
    })?;
    let link = fs::read_link(Path::new("/sys/dev/block").join(id)).ok()?;
    Some(link.file_name()?.to_string_lossy().into_owned())
}

#[cfg(not(target_os = "linux"))]
fn root_device(_mount_point: &Path) -> Option<String> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    #[test]
    fn process_times_survive_a_non_utf8_command_name() {
        let stat = b"42 (bad)\xff) S 1 2 3 4 5 6 7 8 9 10 250 75 0 0 0 0 7 0\n";
        let reading = parse_proc_stat(stat, 100.0).unwrap();
        assert_eq!(
            (reading.user_s, reading.system_s, reading.threads),
            (2.5, 0.75, 7)
        );
    }

    #[test]
    fn cgroup_limits_come_from_the_leaf_cgroup() {
        let dir = tempfile::tempdir().unwrap();
        let write = |rel: &str, text: &str| {
            let path = dir.path().join(rel);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, text).unwrap();
        };
        let cgroup = dir.path().join("sys/fs/cgroup");
        write("1/cgroup", "0::/kubepods/pod123/container456\n");
        write(
            "1/mountinfo",
            &format!(
                "1 0 0:1 /kubepods {} rw,relatime - cgroup2 cgroup rw\n",
                cgroup.display()
            ),
        );
        write("1/status", "Name:\tpython\nCpus_allowed_list:\t0-1,3\n");
        write(
            "sys/fs/cgroup/pod123/container456/memory.max",
            "8589934592\n",
        );
        write(
            "sys/fs/cgroup/pod123/container456/cpu.max",
            "400000 100000\n",
        );

        let limits = detect_cgroup(dir.path(), 1, 8).unwrap();
        assert_eq!(limits.dir, cgroup.join("pod123/container456"));
        assert_eq!(limits.memory_limit, Some(8 << 30));
        assert_eq!(limits.cpu_limit, 3.0);
        assert!(limits.cpu_quota);
        assert!(detect_cgroup(dir.path(), 2, 8).is_none());
    }

    #[test]
    fn cpu_temperature_prefers_the_package_sensor_and_skips_bad_readings() {
        let temp = |sensors: &[(&str, f32)]| cpu_temperature(sensors.iter().copied());
        assert_eq!(
            temp(&[
                ("coretemp Package id 0", 60.0),
                ("coretemp Core 0", 50.0),
                ("coretemp Core 1", 70.0),
                ("nvme Composite", 40.0),
            ]),
            Some(60.0)
        );
        assert_eq!(
            temp(&[("k10temp Tctl", 0.0), ("k10temp Tccd1", 55.0)]),
            Some(55.0)
        );
        assert_eq!(temp(&[("acpitz temp1", 45.0)]), None);
    }

    #[test]
    fn the_host_reports_its_own_process() {
        let host = Host::new();
        let scope = Scope {
            pid: std::process::id(),
            host_details: true,
            ..Default::default()
        };
        let cpu = Field::ProcessCpu;
        let first = host.sweep(std::slice::from_ref(&scope));
        let readings = &first.scoped[&scope];
        let mut sockets = host.sockets.clone();
        let index = sockets[0].index;
        let values = [
            (Field::CpuSocketUser(index), 2.0),
            (Field::CpuSocketSystem(index), 1.0),
        ];
        let job = crate::job::Job::default();
        let record = crate::record::typed_record(&first, Some(readings), &values, &[], &job, &[]);
        sockets[0].user_time_s = Some(2.0);
        sockets[0].system_time_s = Some(1.0);
        assert_eq!(record.host.unwrap().cpu.unwrap().sockets, sockets);
        assert!(readings.record.process.as_ref().unwrap().rss_bytes.unwrap() > 0);
        let host_metrics = readings.record.host.as_ref().unwrap();
        let ratio = host_metrics.memory.as_ref().unwrap().used_ratio.unwrap();
        assert!(ratio > 0.0 && ratio <= 1.0);
        assert!(!host_metrics.cpu.as_ref().unwrap().cores.is_empty());
        assert!(!readings.averages.iter().any(|(key, _)| *key == cpu));

        // Busy enough that the CPU time advances.
        let start = std::time::Instant::now();
        while start.elapsed() < Duration::from_millis(300) {
            std::hint::black_box(start.elapsed());
        }
        let second = host.sweep(std::slice::from_ref(&scope));
        let averaged = |field: Field| {
            second.scoped[&scope]
                .averages
                .iter()
                .any(|(key, _)| *key == field)
        };
        assert!(averaged(Field::ProcessCpu));
        if cfg!(any(target_os = "linux", target_os = "macos")) {
            assert!(averaged(Field::ProcessCpuUser) && averaged(Field::ProcessCpuSystem));
            let user_time = |sample: &Sample| {
                sample.scoped[&scope]
                    .counters
                    .iter()
                    .find(|(key, _)| *key == Field::ProcessCpuUserTime)
                    .map(|(_, value)| *value)
                    .unwrap()
            };
            assert!(user_time(&second) > user_time(&first));
        }
        assert!(!second.processes.is_empty());
    }

    #[test]
    fn cpu_packages_and_their_times_come_from_sysfs_and_proc_stat() {
        let dir = tempfile::tempdir().unwrap();
        for (cpu, package, core) in [(0, 0, 0), (1, 0, 0), (2, 1, 0), (3, 1, 1)] {
            let topology = dir.path().join(format!("cpu{cpu}/topology"));
            fs::create_dir_all(&topology).unwrap();
            fs::write(topology.join("physical_package_id"), format!("{package}\n")).unwrap();
            fs::write(topology.join("core_id"), format!("{core}\n")).unwrap();
        }
        fs::create_dir_all(dir.path().join("cpufreq")).unwrap();

        let (sockets, package_of) = cpu_packages(dir.path(), &System::new(), (3, 4));
        let counts: Vec<_> = sockets
            .iter()
            .map(|socket| (socket.index, socket.physical_cores, socket.logical_cpus))
            .collect();
        assert_eq!(counts, [(0, Some(1), Some(2)), (1, Some(2), Some(2))]);

        let stat = "cpu  9 9 9 9 9 9 9 0 0 0\n\
                    cpu0 100 10 50 7 7 5 5 3 0 0\n\
                    cpu1 100 0 50 0 0 0 0 0 0 0\n\
                    cpu2 200 0 0 0 0 0 0 0 0 0\n\
                    cpu3 0 0 100 0 0 0 0 0 0 0\n\
                    intr 1 2\n";
        assert_eq!(
            socket_times(stat, &package_of, 1.0),
            BTreeMap::from([(0, (210.0, 110.0)), (1, (200.0, 100.0))])
        );
    }

    #[cfg(unix)]
    #[test]
    fn a_sweep_stats_only_the_requested_disk_paths() {
        let host = Host::new();
        let scope = Scope {
            disk_paths: vec!["/".into()],
            ..Default::default()
        };
        let sample = host.sweep(std::slice::from_ref(&scope));
        let host_metrics = sample.scoped[&scope].record.host.as_ref().unwrap();
        assert!(host_metrics.disk_usage[0].used_ratio.is_some());
        let state = host.state.lock().unwrap();
        assert!(state.disks.list().iter().all(|d| d.total_space() == 0));
    }
}
