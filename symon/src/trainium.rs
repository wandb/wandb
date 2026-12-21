//! AWS Trainium metrics via neuron-monitor.
//!
//! `neuron-monitor -c <config>` prints one JSON report per period on its
//! stdout. The latest report is kept, and each subscriber gets the
//! `neuron_runtime_data` entry of its process as typed NeuronCores and host
//! memory.

use std::collections::BTreeMap;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use log::debug;
use serde_json::Value;
use tempfile::{NamedTempFile, TempPath};
use tokio::io::{AsyncBufReadExt, BufReader};
use tokio::process::{Child, Command};
use tokio::sync::watch;

use crate::metrics::{Readings, Sample, Scope};
use crate::monitors::Collector;
use crate::wandb_internal::{
    AcceleratorMetrics, AcceleratorType, Binding, EnvironmentRecord, SystemMetricsSample,
    TrainiumHostMetrics, TrainiumInfo, TrainiumMetrics, accelerator_metrics::Vendor,
};

const DEFAULT_BINARY: &str = "/opt/aws/neuron/bin/neuron-monitor";

/// The neuron-monitor configuration used when the subscriber gives none.
const DEFAULT_CONFIG: &str = r#"{
  "period": "1s",
  "neuron_runtimes": [
    {
      "tag_filter": ".*",
      "metrics": [
        {"type": "neuroncore_counters"},
        {"type": "memory_used"},
        {"type": "neuron_runtime_vcpu_usage"}
      ]
    }
  ],
  "system_metrics": [
    {"type": "vcpu_usage"},
    {"type": "memory_info"},
    {"type": "neuron_hw_counters"}
  ]
}"#;

pub struct Trainium {
    binary: PathBuf,
    /// The neuron-monitor process, started on the first sweep with a subscriber.
    monitor: Mutex<Option<NeuronMonitor>>,
}

struct NeuronMonitor {
    child: Child,
    // An old reader can finish after a restart. Its reports stay with that child.
    latest: watch::Receiver<Option<Arc<Value>>>,
    // The child reads its config after spawn returns. Only generated files
    // belong to us and should be removed when the child is dropped.
    _config: Option<TempPath>,
}

fn default_config(scopes: &[Scope]) -> std::io::Result<TempPath> {
    // neuron-monitor averages over its period. Use the shortest interval.
    let period = scopes
        .iter()
        .map(|scope| scope.interval.as_secs())
        .min()
        .unwrap_or(1)
        .max(1);
    let mut file = NamedTempFile::with_suffix(".json")?;
    let config = DEFAULT_CONFIG.replace("1s", &format!("{period}s"));
    file.write_all(config.as_bytes())?;
    Ok(file.into_temp_path())
}

impl Trainium {
    /// Returns None unless neuron-monitor is installed.
    pub fn new() -> Option<Self> {
        let on_path = std::env::var_os("PATH").map(|path| {
            std::env::split_paths(&path)
                .map(|dir| dir.join("neuron-monitor"))
                .collect::<Vec<_>>()
        });
        let binary = on_path
            .unwrap_or_default()
            .into_iter()
            .chain(std::iter::once(PathBuf::from(DEFAULT_BINARY)))
            .find(|path| path.is_file())?;
        debug!("Trainium: using {}", binary.display());
        Some(Self {
            binary,
            monitor: Mutex::new(None),
        })
    }

    fn latest(&self) -> Option<Arc<Value>> {
        let monitor = self.monitor.lock().unwrap_or_else(|e| e.into_inner());
        monitor.as_ref()?.latest.borrow().clone()
    }

    /// Retry an exited monitor on the next sweep with a subscriber.
    fn start(&self, scopes: &[Scope]) -> std::io::Result<()> {
        let mut monitor = self.monitor.lock().unwrap_or_else(|e| e.into_inner());
        if let Some(running) = monitor.as_mut() {
            let Some(status) = running.child.try_wait()? else {
                return Ok(());
            };
            debug!("Trainium: neuron-monitor exited with {status}");
            *monitor = None;
        }
        let mut generated = None;
        let config: &Path = match scopes
            .iter()
            .find(|scope| !scope.neuron_monitor_config_path.is_empty())
        {
            Some(scope) => Path::new(&scope.neuron_monitor_config_path),
            None => generated.insert(default_config(scopes)?),
        };
        let mut process = Command::new(&self.binary)
            .arg("-c")
            .arg(config)
            .stdout(Stdio::piped())
            .kill_on_drop(true)
            .spawn()?;
        let stdout = process.stdout.take().expect("stdout is piped");
        let (tx, latest) = watch::channel(None);
        tokio::spawn(async move {
            let mut lines = BufReader::new(stdout).lines();
            while let Ok(Some(line)) = lines.next_line().await {
                match serde_json::from_str(&line) {
                    Ok(report) => {
                        if tx.send(Some(Arc::new(report))).is_err() {
                            break;
                        }
                    }
                    Err(e) => debug!("Trainium: unparseable neuron-monitor output: {e}"),
                }
            }
        });
        *monitor = Some(NeuronMonitor {
            child: process,
            latest,
            _config: generated,
        });
        Ok(())
    }
}

#[async_trait::async_trait]
impl Collector for Trainium {
    async fn collect_metrics(
        &self,
        scopes: &[Scope],
    ) -> Result<Sample, Box<dyn std::error::Error>> {
        let mut sample = Sample::default();
        if scopes.is_empty() {
            return Ok(sample);
        }
        self.start(scopes)?;
        let Some(report) = self.latest() else {
            return Ok(sample);
        };
        // Under torchrun, each process reports the NeuronCore of its rank.
        let local_rank = std::env::var("LOCAL_RANK")
            .ok()
            .filter(|rank| !rank.is_empty());
        let entries = report["neuron_runtime_data"]
            .as_array()
            .map(Vec::as_slice)
            .unwrap_or_default();
        for scope in scopes {
            let Some(entry) = runtime_entry(entries, scope.pid, local_rank.as_deref()) else {
                continue;
            };
            let record = record(entry, scope.pid, local_rank.as_deref());
            if record != SystemMetricsSample::default() {
                sample.scoped.insert(
                    scope.clone(),
                    Readings {
                        record,
                        ..Default::default()
                    },
                );
            }
        }
        Ok(sample)
    }

    async fn collect_metadata(&self) -> EnvironmentRecord {
        let mut metadata = EnvironmentRecord::default();
        // neuron-monitor may take a few seconds to print its first report.
        for _ in 0..50 {
            if let Some(info) = self
                .latest()
                .as_ref()
                .map(|report| &report["neuron_hardware_info"])
                .filter(|info| info.is_object())
            {
                metadata.trainium = Some(TrainiumInfo {
                    name: "Trainium".to_string(),
                    vendor: "AWS".to_string(),
                    neuron_device_count: info["neuron_device_count"].as_u64().unwrap_or(0) as u32,
                    neuroncore_per_device_count: info["neuroncore_per_device_count"]
                        .as_u64()
                        .unwrap_or(0) as u32,
                });
                return metadata;
            }
            tokio::time::sleep(Duration::from_millis(100)).await;
        }
        metadata
    }

    fn shutdown(&self) {
        // The child was spawned with kill_on_drop.
        *self.monitor.lock().unwrap_or_else(|e| e.into_inner()) = None;
    }
}

/// Prefer the subscriber's process. When the runtime reports PIDs from a
/// different namespace, use the entry that reports this rank's NeuronCore.
fn runtime_entry<'a>(
    entries: &'a [Value],
    pid: u32,
    local_rank: Option<&str>,
) -> Option<&'a Value> {
    if let Some(entry) = entries
        .iter()
        .find(|entry| entry["pid"].as_f64() == Some(f64::from(pid)))
    {
        return Some(entry);
    }
    let rank = local_rank?;
    entries.iter().find(|entry| {
        let report = &entry["report"];
        let counters = &report["neuroncore_counters"]["neuroncores_in_use"];
        let used = &report["memory_used"]["neuron_runtime_used_bytes"]["usage_breakdown"];
        entry["pid"].is_number()
            && (counters.get(rank).is_some() || used["neuroncore_memory_usage"].get(rank).is_some())
    })
}

/// Reads NeuronCores and host memory from a `neuron_runtime_data` entry.
/// With `local_rank` set, only that NeuronCore is reported.
fn record(entry: &Value, scope_pid: u32, local_rank: Option<&str>) -> SystemMetricsSample {
    let report = &entry["report"];
    let keep = |core: &str| local_rank.is_none_or(|rank| rank == core);
    let bytes = |value: &Value| value.as_f64().map(|value| value as u64);
    let mut cores: BTreeMap<u32, AcceleratorMetrics> = BTreeMap::new();

    for (name, counters) in fields(&report["neuroncore_counters"]["neuroncores_in_use"]) {
        if keep(name)
            && let Some(device) = neuroncore(&mut cores, name)
        {
            device.utilization_ratio = counters["neuroncore_utilization"]
                .as_f64()
                .map(|percent| percent / 100.0);
        }
    }
    let used = &report["memory_used"]["neuron_runtime_used_bytes"];
    for (name, usage) in fields(&used["usage_breakdown"]["neuroncore_memory_usage"]) {
        if keep(name)
            && let Some(device) = neuroncore(&mut cores, name)
            && let Some(Vendor::Trainium(trainium)) = &mut device.vendor
        {
            trainium.memory_constants_bytes = bytes(&usage["constants"]);
            trainium.memory_model_code_bytes = bytes(&usage["model_code"]);
            trainium.memory_model_shared_scratchpad_bytes =
                bytes(&usage["model_shared_scratchpad"]);
            trainium.memory_runtime_bytes = bytes(&usage["runtime_memory"]);
            trainium.memory_tensors_bytes = bytes(&usage["tensors"]);
        }
    }

    if scope_pid > 0 && entry["pid"].as_f64() == Some(f64::from(scope_pid)) {
        for core in cores.values_mut() {
            core.set_binding(Binding::Process);
        }
    }

    let host = &used["usage_breakdown"]["host"];
    let trainium_host = TrainiumHostMetrics {
        host_memory_bytes: bytes(&used["host"]),
        device_memory_bytes: bytes(&used["neuron_device"]),
        host_memory_application_bytes: bytes(&host["application_memory"]),
        host_memory_constants_bytes: bytes(&host["constants"]),
        host_memory_dma_buffers_bytes: bytes(&host["dma_buffers"]),
        host_memory_tensors_bytes: bytes(&host["tensors"]),
    };
    SystemMetricsSample {
        accelerators: cores.into_values().collect(),
        trainium_host: (trainium_host != TrainiumHostMetrics::default()).then_some(trainium_host),
        ..Default::default()
    }
}

/// The accelerator of the NeuronCore named `name`, added if missing.
fn neuroncore<'a>(
    cores: &'a mut BTreeMap<u32, AcceleratorMetrics>,
    name: &str,
) -> Option<&'a mut AcceleratorMetrics> {
    let index = name.parse().ok()?;
    Some(cores.entry(index).or_insert_with(|| AcceleratorMetrics {
        r#type: AcceleratorType::AwsTrainium as i32,
        index,
        source: "neuron-monitor".to_string(),
        vendor: Some(Vendor::Trainium(TrainiumMetrics::default())),
        ..Default::default()
    }))
}

/// The fields of a JSON object; none for any other value.
fn fields(value: &Value) -> impl Iterator<Item = (&str, &Value)> {
    value
        .as_object()
        .into_iter()
        .flatten()
        .map(|(key, value)| (key.as_str(), value))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn an_exited_monitor_cannot_keep_reporting_its_last_sample() {
        let mut child = Command::new("/bin/true").spawn().unwrap();
        child.wait().await.unwrap();
        let (_, latest) = watch::channel(Some(Arc::new(serde_json::json!({"old": true}))));
        let collector = Trainium {
            binary: "/bin/true".into(),
            monitor: Mutex::new(Some(NeuronMonitor {
                child,
                latest,
                _config: None,
            })),
        };
        collector.start(&[Scope::default()]).unwrap();
        assert!(collector.latest().is_none());
    }

    #[test]
    fn a_local_rank_does_not_select_the_first_process() {
        let entry = |pid: u32, rank: &str| {
            serde_json::json!({
                "pid": pid,
                "report": {"neuroncore_counters": {"neuroncores_in_use": {(rank): {}}}},
            })
        };
        let entries = [entry(10, "0"), entry(20, "1")];
        assert_eq!(runtime_entry(&entries, 20, Some("0")), Some(&entries[1]));
        assert_eq!(runtime_entry(&entries, 20, Some("1")), Some(&entries[1]));
        assert_eq!(runtime_entry(&entries, 99, Some("1")), Some(&entries[1]));
        assert_eq!(runtime_entry(&entries, 99, Some("2")), None);
    }

    #[test]
    fn concurrent_monitors_keep_their_own_sampling_period() {
        let config = |secs| {
            default_config(&[Scope {
                interval: Duration::from_secs(secs),
                ..Default::default()
            }])
            .unwrap()
        };
        let first = config(5);
        let second = config(10);
        let period = |path: &Path| {
            let bytes = std::fs::read(path).unwrap();
            serde_json::from_slice::<Value>(&bytes).unwrap()["period"].clone()
        };
        assert_eq!(period(&first), "5s");
        assert_eq!(period(&second), "10s");
    }

    #[test]
    fn reads_a_report_into_neuroncores_and_host_memory() {
        let report = serde_json::json!({
            "neuroncore_counters": {
                "neuroncores_in_use": {"0": {"neuroncore_utilization": 1.3631567613356375}}
            },
            "memory_used": {
                "neuron_runtime_used_bytes": {
                    "host": 610705408,
                    "neuron_device": 102298328,
                    "usage_breakdown": {
                        "host": {
                            "application_memory": 609656832,
                            "constants": 0,
                            "dma_buffers": 1048576,
                            "tensors": 0
                        },
                        "neuroncore_memory_usage": {
                            "0": {
                                "constants": 196608,
                                "model_code": 101125344,
                                "model_shared_scratchpad": 0,
                                "runtime_memory": 0,
                                "tensors": 943608
                            }
                        }
                    }
                }
            }
        });

        let read = |entry_pid: u32, scope_pid| {
            let entry = serde_json::json!({"pid": entry_pid, "report": report});
            record(&entry, scope_pid, Some("0"))
        };
        let record = read(101, 101);

        let host = record.trainium_host.unwrap();
        assert_eq!(host.host_memory_bytes, Some(610705408));
        assert_eq!(host.device_memory_bytes, Some(102298328));
        assert_eq!(host.host_memory_application_bytes, Some(609656832));
        let [core] = record.accelerators.as_slice() else {
            panic!("expected one NeuronCore");
        };
        assert_eq!(core.binding(), Binding::Process);
        assert_eq!(core.utilization_ratio, Some(1.3631567613356375 / 100.0));
        let Some(Vendor::Trainium(memory)) = &core.vendor else {
            panic!("no Trainium fields");
        };
        assert_eq!(memory.memory_model_code_bytes, Some(101125344));
        for (entry_pid, scope_pid) in [(101, 202), (101, 0), (0, 0)] {
            let fallback = read(entry_pid, scope_pid);
            assert_eq!(fallback.accelerators[0].binding(), Binding::Unspecified);
        }
    }
}
