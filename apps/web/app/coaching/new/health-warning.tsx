import { healthDetectionText, type HealthDetection } from "@/lib/health-check";
export function HealthWarning({ detections, field }: { detections: HealthDetection[]; field: string }) {
 const d = detections.find(item => item.field === field);
 return d ? <span data-health-field={field} role="alert" className="block text-sm text-red-400">{healthDetectionText(d)}</span> : null;
}
