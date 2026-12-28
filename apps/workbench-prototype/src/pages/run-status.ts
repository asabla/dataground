import type { Model } from "../model";

export const runLabel = (model: Model) =>
  ({
    question: "Waiting for answer",
    approval: "Waiting for approval",
    succeeded: "Succeeded",
    denied: "Stopped: approval denied",
    cancelling: "Cancelling",
    cancelled: "Cancelled",
  })[model.run];

export const runTone = (model: Model) =>
  model.run === "succeeded"
    ? "success"
    : ["question", "approval", "cancelling"].includes(model.run)
      ? "warning"
      : "neutral";
