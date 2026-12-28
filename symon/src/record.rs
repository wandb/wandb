//! Builds the record one client receives from a [`Sample`].
//!
//! A sample covers every device and every process. A client sees only the
//! GPUs it asked for, each with its binding to the client's process: PROCESS
//! for the GPUs the process uses, and what its job says for the others.

use crate::job::Job;
use crate::metrics::{self, Field, Readings, Sample};
use crate::wandb_internal::{AcceleratorType, Binding, SystemMetricsSample};

/// The typed record for a client monitoring the processes in `pids`, which
/// belong to `job`.
///
/// `scoped` holds the readings specific to this client and `values` its
/// averages and its counters since their baselines. An empty
/// `gpu_device_ids` selects every GPU.
pub fn typed_record(
    sample: &Sample,
    scoped: Option<&Readings>,
    values: &[(Field, f64)],
    pids: &[u32],
    job: &Job,
    gpu_device_ids: &[i32],
) -> SystemMetricsSample {
    let mut record = sample.record.clone();
    for (field, value) in values {
        field.set(&mut record, *value);
    }
    record.accelerators.retain(|device| {
        let gpu = matches!(
            device.r#type(),
            AcceleratorType::NvidiaGpu | AcceleratorType::AmdGpu | AcceleratorType::AppleGpu
        );
        !gpu || gpu_device_ids.is_empty() || gpu_device_ids.contains(&(device.index as i32))
    });
    for device in &mut record.accelerators {
        if device.source == "dcgm" {
            // DCGM numbers GPUs in the host engine's view.
            continue;
        }
        let binding = if device.source == "nvml"
            && sample
                .gpu_pids
                .get(&(device.index, device.uuid.clone()))
                .is_some_and(|users| users.iter().any(|pid| pids.contains(pid)))
        {
            Binding::Process
        } else {
            job.binding(device)
        };
        device.set_binding(binding);
    }
    // Scoped devices bypass the device filter and keep their collector's binding.
    if let Some(readings) = scoped {
        metrics::merge(&mut record, &readings.record);
    }
    record
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::metrics::NvidiaRate;
    use crate::wandb_internal::AcceleratorMetrics;

    #[test]
    fn binds_gpus_and_preserves_the_nvml_compute_count() {
        let gpu = |index, source: &str, uuid: &str, process_count| AcceleratorMetrics {
            r#type: AcceleratorType::NvidiaGpu as i32,
            index,
            uuid: uuid.to_string(),
            source: source.to_string(),
            process_count,
            ..Default::default()
        };
        let sample = Sample {
            record: SystemMetricsSample {
                accelerators: vec![
                    gpu(0, "nvml", "", None),
                    gpu(1, "nvml", "GPU-1", Some(1)),
                    gpu(1, "dcgm", "", None),
                    AcceleratorMetrics {
                        r#type: AcceleratorType::AmdGpu as i32,
                        source: "rocm-smi".to_string(),
                        ..Default::default()
                    },
                ],
                ..Default::default()
            },
            gpu_pids: [
                ((0, String::new()), vec![42]),
                ((1, "GPU-1".to_string()), vec![7, 8]),
            ]
            .into(),
            ..Default::default()
        };

        let record = typed_record(&sample, None, &[], &[42], &Job::default(), &[]);

        let bound: Vec<_> = record
            .accelerators
            .iter()
            .map(|device| (device.uuid.as_str(), device.binding(), device.process_count))
            .collect();
        assert_eq!(
            bound,
            [
                ("", Binding::Process, None),
                ("GPU-1", Binding::Visible, Some(1)),
                ("", Binding::Unspecified, None),
                ("", Binding::Visible, None),
            ]
        );
    }

    #[test]
    fn typed_record_sets_averages_filters_gpus_and_binds_them() {
        let gpu = |index| AcceleratorMetrics {
            r#type: AcceleratorType::NvidiaGpu as i32,
            index,
            source: "nvml".to_string(),
            ..Default::default()
        };
        let sample = Sample {
            record: SystemMetricsSample {
                accelerators: vec![gpu(0), gpu(1)],
                ..Default::default()
            },
            gpu_pids: [
                ((0, String::new()), vec![42]),
                ((1, String::new()), vec![7]),
            ]
            .into(),
            ..Default::default()
        };
        let values = [
            (Field::Nvidia("nvml", 0, NvidiaRate::SmActive), 0.5),
            (Field::Nvidia("nvml", 1, NvidiaRate::SmActive), 0.51),
        ];

        let record = typed_record(&sample, None, &values, &[7], &Job::default(), &[0]);

        let [device] = record.accelerators.as_slice() else {
            panic!("expected one GPU: {:?}", record.accelerators);
        };
        assert_eq!(device.index, 0);
        assert_eq!(device.binding(), Binding::Visible);
        let Some(crate::wandb_internal::accelerator_metrics::Vendor::Nvidia(nvidia)) =
            &device.vendor
        else {
            panic!("no NVIDIA fields");
        };
        assert_eq!(nvidia.sm_active_ratio, Some(0.5));
    }
}
