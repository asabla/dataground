import type { AriaAttributes } from "react";
import { Button as AriaButton, type ButtonProps as AriaButtonProps } from "react-aria-components";

export type ButtonVariant = "primary" | "secondary" | "quiet" | "danger";

export interface ButtonProps
  extends Omit<
    AriaButtonProps,
    "className" | "onPress" | "aria-current" | "aria-controls" | "aria-busy" | "aria-disabled"
  > {
  className?: string;
  onPress?: AriaButtonProps["onPress"] | undefined;
  "aria-current"?: AriaButtonProps["aria-current"] | undefined;
  "aria-controls"?: AriaButtonProps["aria-controls"] | undefined;
  "aria-busy"?: AriaAttributes["aria-busy"] | undefined;
  "aria-disabled"?: AriaButtonProps["aria-disabled"] | undefined;
  variant?: ButtonVariant;
}

export function Button({
  className,
  variant = "secondary",
  onPress,
  "aria-current": ariaCurrent,
  "aria-controls": ariaControls,
  "aria-busy": ariaBusy,
  "aria-disabled": ariaDisabled,
  ...props
}: ButtonProps) {
  return (
    <AriaButton
      {...props}
      {...(onPress === undefined ? {} : { onPress })}
      {...(ariaCurrent === undefined ? {} : { "aria-current": ariaCurrent })}
      {...(ariaControls === undefined ? {} : { "aria-controls": ariaControls })}
      {...(ariaBusy === undefined ? {} : { "aria-busy": ariaBusy })}
      {...(ariaDisabled === undefined ? {} : { "aria-disabled": ariaDisabled })}
      className={({ isDisabled, isFocusVisible, isHovered, isPressed }) =>
        [
          "dg-button",
          `dg-button--${variant}`,
          isHovered && "is-hovered",
          isPressed && "is-pressed",
          isFocusVisible && "is-focus-visible",
          isDisabled && "is-disabled",
          className,
        ]
          .filter(Boolean)
          .join(" ")
      }
      data-variant={variant}
    />
  );
}
