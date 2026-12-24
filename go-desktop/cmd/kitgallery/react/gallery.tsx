// The real HeroUI components in the states cmd/kitgallery draws, each at the
// same place as there: cell(col, row) is the whole layout.
import {
	ArrowPathIcon,
	BookOpenIcon,
	ComputerDesktopIcon,
	EyeIcon,
	MoonIcon,
	PlusIcon,
	ServerIcon,
	SunIcon,
	TagIcon,
	TrashIcon,
	UserGroupIcon,
	XMarkIcon,
} from "@heroicons/react/24/solid";
import {
	Accordion,
	Alert,
	AlertDialog,
	Avatar,
	Button,
	Card,
	Checkbox,
	CheckboxGroup,
	Chip,
	CloseButton,
	Description,
	Disclosure,
	Dropdown,
	ErrorMessage,
	FieldError,
	Fieldset,
	Form,
	Header,
	Input,
	InputGroup,
	Label,
	Link,
	ListBox,
	Modal,
	NumberField,
	ScrollShadow,
	SearchField,
	Select,
	Separator,
	Spinner,
	Surface,
	Switch,
	Table,
	Tabs,
	Tag,
	TagGroup,
	TextArea,
	TextField,
	Toast,
	toast,
	ToggleButton,
	ToggleButtonGroup,
	Tooltip,
} from "@heroui/react";
import type { ReactNode } from "react";
import { useEffect } from "react";
import { createRoot } from "react-dom/client";
import "../src/lib/i18n";
import {
	Empty,
	EmptyDescription,
	EmptyHeader,
	EmptyTitle,
} from "../src/components/ui/empty";
import { ErrorBoundary } from "../src/components/ui/error-boundary";
import "./gallery.css";

const params = new URLSearchParams(location.search);
const theme = params.get("theme") ?? "light";
document.documentElement.classList.add(theme);
document.documentElement.dataset.theme = theme;

function At({
	x,
	y,
	w,
	force,
	on,
	children,
}: {
	x: number;
	y: number;
	w?: number;
	force?: "hover" | "pressed" | "focus";
	on?: string;
	children: ReactNode;
}) {
	return (
		<div
			style={{ position: "absolute", left: x, top: y, width: w }}
			data-force={force}
			data-on={on}
		>
			{children}
		</div>
	);
}

// React Aria marks states with attributes, so setting them draws the state.
function applyForced() {
	const attr = {
		hover: "data-hovered",
		pressed: "data-pressed",
		focus: "data-focus-visible",
	};
	for (const box of document.querySelectorAll<HTMLElement>("[data-force]")) {
		const target = box.dataset.on
			? box.querySelector(box.dataset.on)
			: box.firstElementChild;
		const force = box.dataset.force as keyof typeof attr;
		target?.setAttribute(attr[force], "true");
		if (force === "focus")
			target?.setAttribute("data-focus-within", "true");
		if (force === "focus") target?.setAttribute("data-focused", "true");
	}
}

const forces = [undefined, "hover", "pressed", "focus"] as const;

function Buttons() {
	const variants = [
		"primary",
		"secondary",
		"tertiary",
		"ghost",
		"outline",
		"danger",
		"danger-soft",
	] as const;
	const names = [
		"Primary",
		"Secondary",
		"Tertiary",
		"Ghost",
		"Outline",
		"Danger",
		"Soft",
	];
	return (
		<>
			{variants.map((v, row) => {
				const y = 24 + row * 48;
				return (
					<div key={v}>
						{forces.map((force, col) => (
							<At
								key={col}
								x={24 + col * 130}
								y={y}
								force={force}
							>
								<Button variant={v}>{names[row]}</Button>
							</At>
						))}
						<At x={24 + 4 * 130} y={y}>
							<Button variant={v} isDisabled>
								{names[row]}
							</Button>
						</At>
						<At x={24 + 5 * 130} y={y}>
							<Button variant={v} isPending>
								<Spinner color="current" size="sm" />
							</Button>
						</At>
					</div>
				);
			})}
			<At x={24} y={368}>
				<Button size="sm">Small</Button>
			</At>
			<At x={154} y={368}>
				<Button size="md">Medium</Button>
			</At>
			<At x={284} y={368}>
				<Button size="lg">Large</Button>
			</At>
			<At x={414} y={368}>
				<Button size="sm" variant="secondary">
					<PlusIcon className="size-4" />
					Add pair
				</Button>
			</At>
			<At x={544} y={368}>
				<Button variant="secondary">
					<ArrowPathIcon className="size-4" />
					Reload
				</Button>
			</At>
			<At x={24} y={424}>
				<Button
					isIconOnly
					size="sm"
					variant="ghost"
					aria-label="Remove"
				>
					<XMarkIcon className="size-4" />
				</Button>
			</At>
			<At x={72} y={424} force="hover">
				<Button
					isIconOnly
					size="sm"
					variant="ghost"
					aria-label="Remove"
				>
					<XMarkIcon className="size-4" />
				</Button>
			</At>
			<At x={120} y={424}>
				<Button isIconOnly variant="secondary" aria-label="Delete">
					<TrashIcon className="size-4" />
				</Button>
			</At>
			<At x={168} y={424} force="focus">
				<Button isIconOnly variant="secondary" aria-label="Delete">
					<TrashIcon className="size-4" />
				</Button>
			</At>
			<At x={216} y={424}>
				<Button
					isIconOnly
					size="lg"
					variant="tertiary"
					aria-label="Tags"
				>
					<TagIcon className="size-4" />
				</Button>
			</At>
			<At x={272} y={428}>
				<CloseButton />
			</At>
			<At x={312} y={428} force="hover">
				<CloseButton />
			</At>
		</>
	);
}

function Field(props: {
	value?: string;
	invalid?: boolean;
	disabled?: boolean;
	variant?: "primary" | "secondary";
	area?: boolean;
	required?: boolean;
}) {
	return (
		<TextField
			className="w-full"
			defaultValue={props.value}
			isInvalid={props.invalid}
			isDisabled={props.disabled}
			isRequired={props.required}
			variant={props.variant}
		>
			<Label>Name</Label>
			{props.area ? (
				<TextArea placeholder="Server name" rows={3} />
			) : (
				<Input placeholder="Server name" />
			)}
			{props.invalid ? (
				<FieldError>Name is required</FieldError>
			) : (
				<Description>Shown in the list</Description>
			)}
		</TextField>
	);
}

function Search(props: { value?: string; variant?: "secondary" }) {
	return (
		<SearchField
			aria-label="Search"
			className="w-full"
			defaultValue={props.value}
			variant={props.variant}
		>
			<SearchField.Group>
				<SearchField.SearchIcon />
				<SearchField.Input placeholder="Search skills" />
				<SearchField.ClearButton />
			</SearchField.Group>
		</SearchField>
	);
}

function Fields() {
	const c = (col: number) => 24 + col * 272;
	const input = '[data-slot="input"]';
	return (
		<>
			<At x={c(0)} y={24} w={248}>
				<Field />
			</At>
			<At x={c(1)} y={24} w={248}>
				<Field value="filesystem" />
			</At>
			<At x={c(2)} y={24} w={248} force="focus" on={input}>
				<Field value="filesystem" />
			</At>
			<At x={c(0)} y={120} w={248} force="hover" on={input}>
				<Field required />
			</At>
			<At x={c(1)} y={120} w={248}>
				<Field invalid />
			</At>
			<At x={c(2)} y={120} w={248} force="focus" on={input}>
				<Field invalid />
			</At>
			<At x={c(0)} y={216} w={248}>
				<Field disabled value="filesystem" />
			</At>
			<At x={c(1)} y={216} w={248}>
				<Field variant="secondary" />
			</At>
			<At x={c(2)} y={216} w={248} force="focus" on={input}>
				<Field variant="secondary" value="filesystem" />
			</At>
			<At x={c(0)} y={312} w={248}>
				<Field area value={"one\ntwo"} />
			</At>
			<At x={c(1)} y={312} w={248}>
				<Field area variant="secondary" />
			</At>
			<At x={c(2)} y={312} w={248}>
				<Field invalid variant="secondary" />
			</At>
			<At x={c(0)} y={448} w={248}>
				<Search />
			</At>
			<At x={c(1)} y={448} w={248}>
				<Search value="doc" />
			</At>
			<At
				x={c(2)}
				y={448}
				w={248}
				force="focus"
				on=".search-field__group"
			>
				<Search value="doc" />
			</At>
			<At x={c(0)} y={500} w={248}>
				<Search variant="secondary" />
			</At>
			<At x={c(1)} y={500} w={248}>
				<ErrorMessage>Keys must be unique</ErrorMessage>
			</At>
		</>
	);
}

function Box(props: {
	selected?: boolean;
	indeterminate?: boolean;
	disabled?: boolean;
	variant?: "secondary";
	label?: string;
	value?: string;
}) {
	return (
		<Checkbox
			defaultSelected={props.selected}
			isIndeterminate={props.indeterminate}
			isDisabled={props.disabled}
			variant={props.variant}
			value={props.value}
			aria-label={props.label ? undefined : "box"}
		>
			<Checkbox.Content>
				<Checkbox.Control>
					<Checkbox.Indicator />
				</Checkbox.Control>
				{props.label ?? "Include"}
			</Checkbox.Content>
		</Checkbox>
	);
}

function Toggle(props: { on?: boolean; disabled?: boolean; label?: string }) {
	return (
		<Switch
			defaultSelected={props.on}
			isDisabled={props.disabled}
			aria-label={props.label ? undefined : "switch"}
		>
			<Switch.Content>
				<Switch.Control>
					<Switch.Thumb />
				</Switch.Control>
				{props.label}
			</Switch.Content>
		</Switch>
	);
}

function Themes(props: { force?: boolean }) {
	return (
		<ToggleButtonGroup
			defaultSelectedKeys={["light"]}
			selectionMode="single"
			disallowEmptySelection
			size="sm"
			aria-label="Theme"
		>
			<ToggleButton id="light">
				<SunIcon className="size-4" />
				Light
			</ToggleButton>
			<ToggleButtonGroup.Separator />
			<ToggleButton
				id="dark"
				data-force-self={props.force ? "focus" : undefined}
			>
				<MoonIcon className="size-4" />
				Dark
			</ToggleButton>
			<ToggleButtonGroup.Separator />
			<ToggleButton id="system">
				<ComputerDesktopIcon className="size-4" />
				System
			</ToggleButton>
		</ToggleButtonGroup>
	);
}

function Choices() {
	const c = (col: number) => 24 + col * 150;
	const content = '[data-slot="checkbox-content"]';
	const sw = '[data-slot="switch-content"]';
	return (
		<>
			<At x={c(0)} y={24}>
				<Box />
			</At>
			<At x={c(1)} y={24}>
				<Box selected />
			</At>
			<At x={c(2)} y={24}>
				<Box indeterminate />
			</At>
			<At x={c(3)} y={24} force="hover" on={content}>
				<Box />
			</At>
			<At x={c(4)} y={24} force="focus" on={content}>
				<Box />
			</At>
			<At x={c(0)} y={60}>
				<Box disabled />
			</At>
			<At x={c(1)} y={60}>
				<Box disabled selected />
			</At>
			<At x={c(2)} y={60}>
				<Box variant="secondary" />
			</At>
			<At x={c(3)} y={60}>
				<Box variant="secondary" selected />
			</At>
			<At x={c(0)} y={108} w={200}>
				<CheckboxGroup defaultValue={["mail"]}>
					<Label>Notifications</Label>
					<Box value="mail" label="Mail" />
					<Box value="calendar" label="Calendar" />
					<Box value="chat" label="Chat" />
				</CheckboxGroup>
			</At>
			<At x={c(0)} y={260}>
				<Toggle />
			</At>
			<At x={c(1)} y={260}>
				<Toggle on />
			</At>
			<At x={c(2)} y={260} force="hover" on={sw}>
				<Toggle />
			</At>
			<At x={c(3)} y={260} force="focus" on={sw}>
				<Toggle on />
			</At>
			<At x={c(4)} y={260}>
				<Toggle disabled />
			</At>
			<At x={c(5)} y={260}>
				<Toggle disabled on />
			</At>
			<At x={c(0)} y={296}>
				<Toggle on label="Autostart" />
			</At>
			<At x={c(0)} y={340}>
				<Themes />
			</At>
			<At x={c(0) + 320} y={340}>
				<Themes force />
			</At>
		</>
	);
}

const agents = ["Claude Code", "Codex", "Cursor"];

function Picker(props: {
	value?: string;
	disabled?: boolean;
	invalid?: boolean;
	variant?: "secondary";
}) {
	return (
		<Select
			className="w-full"
			aria-label="Agent"
			placeholder="Select an agent"
			defaultValue={props.value}
			isDisabled={props.disabled}
			isInvalid={props.invalid}
			variant={props.variant}
		>
			<Select.Trigger>
				<Select.Value />
				<Select.Indicator />
			</Select.Trigger>
			<Select.Popover>
				<ListBox>
					{agents.map((a) => (
						<ListBox.Item key={a} id={a} textValue={a}>
							{a}
							<ListBox.ItemIndicator />
						</ListBox.Item>
					))}
				</ListBox>
			</Select.Popover>
		</Select>
	);
}

function Listing(props: {
	mode: "single" | "multiple";
	selected: string[];
	force?: string;
}) {
	return (
		<ListBox
			aria-label="Agents"
			selectionMode={props.mode}
			defaultSelectedKeys={props.selected}
		>
			{agents.map((a) => (
				<ListBox.Item key={a} id={a} textValue={a}>
					<Label>{a}</Label>
					<ListBox.ItemIndicator />
				</ListBox.Item>
			))}
		</ListBox>
	);
}

function Selects() {
	const c = (col: number) => 24 + col * 272;
	const t = ".select__trigger";
	return (
		<>
			<At x={c(0)} y={24} w={248}>
				<Picker />
			</At>
			<At x={c(1)} y={24} w={248}>
				<Picker value="Codex" />
			</At>
			<At x={c(2)} y={24} w={248} force="hover" on={t}>
				<Picker value="Codex" />
			</At>
			<At x={c(0)} y={76} w={248} force="focus" on={t}>
				<Picker value="Codex" />
			</At>
			<At x={c(1)} y={76} w={248}>
				<Picker disabled value="Codex" />
			</At>
			<At x={c(2)} y={76} w={248}>
				<Picker invalid />
			</At>
			<At x={c(0)} y={128} w={248}>
				<Picker variant="secondary" />
			</At>
			<At x={c(0)} y={188} w={248}>
				<Listing mode="single" selected={["Codex"]} />
			</At>
			<At x={c(1)} y={188} w={248}>
				<Listing mode="multiple" selected={["Claude Code", "Cursor"]} />
			</At>
			<At
				x={c(2)}
				y={188}
				w={248}
				force="hover"
				on="[role=option]:nth-child(2)"
			>
				<Listing mode="single" selected={[]} />
			</At>
		</>
	);
}

function Pages() {
	return (
		<Tabs defaultSelectedKey="agents">
			<Tabs.ListContainer>
				<Tabs.List
					aria-label="Settings sections"
					className="inline-flex w-auto"
				>
					{["Appearance", "Agents", "Integrations", "Logs"].map(
						(t) => (
							<Tabs.Tab key={t} id={t.toLowerCase()}>
								{t}
								<Tabs.Indicator />
							</Tabs.Tab>
						),
					)}
				</Tabs.List>
			</Tabs.ListContainer>
			{["appearance", "agents", "integrations", "logs"].map((id) => (
				<Tabs.Panel key={id} id={id} />
			))}
		</Tabs>
	);
}

function TabsAndTable() {
	return (
		<>
			<At x={24} y={24}>
				<Pages />
			</At>
			<At x={440} y={24} force="hover" on="[role=tab]:nth-of-type(3)">
				<Pages />
			</At>
			<At x={24} y={88} force="focus" on="[role=tab]:nth-of-type(2)">
				<Pages />
			</At>
			<At x={24} y={160} w={640}>
				<Table>
					<Table.ScrollContainer>
						<Table.Content aria-label="Marketplaces">
							<Table.Header>
								<Table.Column isRowHeader>Name</Table.Column>
								<Table.Column className="w-[104px] text-right">
									Actions
								</Table.Column>
							</Table.Header>
							<Table.Body>
								{["official", "community", "local"].map((n) => (
									<Table.Row key={n} id={n}>
										<Table.Cell>{n}</Table.Cell>
										<Table.Cell className="text-right">
											Remove
										</Table.Cell>
									</Table.Row>
								))}
							</Table.Body>
						</Table.Content>
					</Table.ScrollContainer>
				</Table>
			</At>
		</>
	);
}

function Display() {
	const c = (col: number) => 24 + col * 100;
	const colors = [
		"default",
		"accent",
		"success",
		"warning",
		"danger",
	] as const;
	return (
		<>
			{colors.map((color, i) => (
				<div key={color}>
					<At x={c(i)} y={24}>
						<Chip size="sm" color={color}>
							{color}
						</Chip>
					</At>
					<At x={c(i)} y={52}>
						<Chip size="sm" variant="soft" color={color}>
							{color}
						</Chip>
					</At>
					<At x={c(i)} y={80}>
						<Chip size="sm" variant="tertiary" color={color}>
							{color}
						</Chip>
					</At>
					<At x={c(i)} y={108}>
						<Chip size="sm" variant="primary" color={color}>
							{color}
						</Chip>
					</At>
				</div>
			))}
			<At x={24} y={144} w={420}>
				<TagGroup
					aria-label="Tags"
					selectionMode="single"
					defaultSelectedKeys={["b"]}
				>
					<TagGroup.List className="flex-wrap">
						<Tag id="a">personal</Tag>
						<Tag id="b">selected</Tag>
						<Tag id="c">work</Tag>
					</TagGroup.List>
				</TagGroup>
			</At>
			<At x={24} y={188}>
				<Avatar size="sm">
					<Avatar.Fallback>AC</Avatar.Fallback>
				</Avatar>
			</At>
			<At x={76} y={188}>
				<Avatar>
					<Avatar.Fallback>AC</Avatar.Fallback>
				</Avatar>
			</At>
			<At x={136} y={188}>
				<Avatar size="lg">
					<Avatar.Fallback>AC</Avatar.Fallback>
				</Avatar>
			</At>
			<At x={204} y={188}>
				<Avatar variant="soft" color="accent">
					<Avatar.Fallback>AC</Avatar.Fallback>
				</Avatar>
			</At>
			<At x={24} y={260} w={300}>
				<Separator />
			</At>
			<At x={344} y={240}>
				<div style={{ height: 40 }} className="flex">
					<Separator orientation="vertical" />
				</div>
			</At>
			<At x={24} y={292}>
				<Spinner size="sm" />
			</At>
			<At x={60} y={292}>
				<Spinner />
			</At>
			<At x={104} y={292}>
				<Spinner size="lg" />
			</At>
		</>
	);
}

function Alerts() {
	const statuses = [
		"default",
		"accent",
		"success",
		"warning",
		"danger",
	] as const;
	return (
		<>
			{statuses.map((status, i) => (
				<At key={status} x={24} y={24 + i * 88} w={520}>
					<Alert status={status}>
						<Alert.Indicator />
						<Alert.Content>
							<Alert.Title>Update available</Alert.Title>
							<Alert.Description>
								Two skills have a newer version at their source.
							</Alert.Description>
						</Alert.Content>
					</Alert>
				</At>
			))}
			<At x={24} y={464} w={520}>
				<Alert status="warning">
					<Alert.Indicator />
					<Alert.Content>
						<Alert.Description>
							The layout of this skill is out of date.
						</Alert.Description>
					</Alert.Content>
					<Button size="sm" variant="secondary">
						Repair
					</Button>
				</Alert>
			</At>
		</>
	);
}

function Fold({ open }: { open: string[] }) {
	return (
		<Accordion variant="surface" defaultExpandedKeys={open}>
			{["Environment", "Headers"].map((title) => (
				<Accordion.Item key={title} id={title}>
					<Accordion.Heading>
						<Accordion.Trigger>
							{title}
							<Accordion.Indicator />
						</Accordion.Trigger>
					</Accordion.Heading>
					<Accordion.Panel>
						<Accordion.Body>No variables set.</Accordion.Body>
					</Accordion.Panel>
				</Accordion.Item>
			))}
		</Accordion>
	);
}

function Disclosed({ open }: { open?: boolean }) {
	return (
		<Disclosure defaultExpanded={open}>
			<Disclosure.Trigger className="flex w-full items-center justify-between">
				Advanced
				<Disclosure.Indicator />
			</Disclosure.Trigger>
			<Disclosure.Content>
				<Disclosure.Body>Timeout in seconds.</Disclosure.Body>
			</Disclosure.Content>
		</Disclosure>
	);
}

function Folds() {
	return (
		<>
			<At x={24} y={24} w={360}>
				<Fold open={["Environment"]} />
			</At>
			<At x={416} y={24} w={360} force="hover" on=".accordion__trigger">
				<Fold open={[]} />
			</At>
			<At x={24} y={240} w={360}>
				<Disclosed />
			</At>
			<At x={416} y={240} w={360}>
				<Disclosed open />
			</At>
			<At x={24} y={340} w={360} force="focus" on=".accordion__trigger">
				<Fold open={[]} />
			</At>
		</>
	);
}

function Dialog() {
	return (
		<Modal.Backdrop isOpen>
			<Modal.Container>
				<Modal.Dialog
					className="sm:max-w-[420px]"
					aria-label="Edit tags"
				>
					<Modal.CloseTrigger />
					<Modal.Header>
						<Modal.Heading>Edit tags for pdf</Modal.Heading>
					</Modal.Header>
					<Modal.Body className="grid gap-3 p-4">
						<TextField className="w-full" aria-label="Add tag">
							<Input variant="secondary" placeholder="New tag" />
						</TextField>
					</Modal.Body>
					<Modal.Footer>
						<Button variant="secondary">Close</Button>
						<Button>Add tag</Button>
					</Modal.Footer>
				</Modal.Dialog>
			</Modal.Container>
		</Modal.Backdrop>
	);
}

function Confirm({ pending }: { pending?: boolean }) {
	return (
		<AlertDialog.Backdrop isOpen>
			<AlertDialog.Container>
				<AlertDialog.Dialog className="sm:max-w-[420px]">
					<AlertDialog.CloseTrigger />
					<AlertDialog.Header>
						<AlertDialog.Icon status="danger" />
						<AlertDialog.Heading>
							Delete provider?
						</AlertDialog.Heading>
					</AlertDialog.Header>
					<AlertDialog.Body>
						This removes the provider and its key. You can't undo
						this.
					</AlertDialog.Body>
					<AlertDialog.Footer>
						<Button variant="tertiary" isDisabled={pending}>
							Cancel
						</Button>
						<Button
							variant="danger"
							isPending={pending}
							isDisabled={pending}
						>
							{pending ? (
								<Spinner size="sm" color="current" />
							) : (
								"Delete"
							)}
						</Button>
					</AlertDialog.Footer>
				</AlertDialog.Dialog>
			</AlertDialog.Container>
		</AlertDialog.Backdrop>
	);
}

function Menu() {
	return (
		<At x={400} y={24}>
			<Dropdown defaultOpen>
				<Button isIconOnly size="sm" variant="ghost" aria-label="More">
					<PlusIcon className="size-4" />
				</Button>
				<Dropdown.Popover placement="bottom end">
					<Dropdown.Menu aria-label="Actions">
						<Dropdown.Item id="edit" textValue="Edit">
							<TagIcon className="size-4 text-muted" />
							<Label>Edit tags</Label>
						</Dropdown.Item>
						<Dropdown.Item id="share" textValue="Manage agents">
							<UserGroupIcon className="size-4 text-muted" />
							<Label>Manage agents</Label>
						</Dropdown.Item>
						<Dropdown.Item
							id="delete"
							textValue="Delete"
							variant="danger"
						>
							<TrashIcon className="size-4 text-danger" />
							<Label>Delete</Label>
						</Dropdown.Item>
					</Dropdown.Menu>
				</Dropdown.Popover>
			</Dropdown>
		</At>
	);
}

function OpenSelect() {
	return (
		<At x={24} y={24} w={248}>
			<Select
				className="w-full"
				aria-label="Agent"
				defaultValue="Codex"
				defaultOpen
				variant="secondary"
			>
				<Select.Trigger>
					<Select.Value />
					<Select.Indicator />
				</Select.Trigger>
				<Select.Popover>
					<ListBox>
						{agents.map((a) => (
							<ListBox.Item key={a} id={a} textValue={a}>
								{a}
								<ListBox.ItemIndicator />
							</ListBox.Item>
						))}
					</ListBox>
				</Select.Popover>
			</Select>
		</At>
	);
}

function Tip() {
	return (
		<At x={200} y={120}>
			<Tooltip isOpen delay={0}>
				<Button
					isIconOnly
					size="sm"
					variant="ghost"
					aria-label="Refresh"
				>
					<ArrowPathIcon className="size-4" />
				</Button>
				<Tooltip.Content>Refresh the list</Tooltip.Content>
			</Tooltip>
		</At>
	);
}

function Toasts() {
	useEffect(() => {
		toast.success("Skill installed", { timeout: 0 });
		toast.warning("One agent was skipped", { timeout: 0 });
		toast.danger("Failed to delete skill", { timeout: 0 });
	}, []);
	return <Toast.Provider placement="bottom end" />;
}

function Single({ kind }: { kind: "success" | "danger" | "warning" | "info" }) {
	useEffect(() => {
		toast[kind]("Skill installed", { timeout: 0 });
	}, [kind]);
	return <Toast.Provider placement="bottom end" />;
}

function Patterns() {
	return (
		<>
			<At x={24} y={24} w={360}>
				<div className="flex">
					<Empty>
						<EmptyHeader>
							<EmptyTitle>Something went wrong</EmptyTitle>
							<EmptyDescription>
								This part of the app couldn't load.
							</EmptyDescription>
						</EmptyHeader>
						<Button variant="outline" size="sm">
							Try again
						</Button>
					</Empty>
				</div>
			</At>
			<At x={416} y={24} w={420}>
				<div className="space-y-2">
					{[
						["API_KEY", "sk-test"],
						["", ""],
					].map(([k, v], i) => (
						<div key={i} className="flex items-start gap-2">
							<Input
								placeholder="Key"
								aria-label="Key"
								defaultValue={k}
								className="min-w-0 flex-1"
							/>
							<Input
								placeholder="Value"
								aria-label="Value"
								defaultValue={v}
								className="min-w-0 flex-1"
							/>
							<Button
								variant="ghost"
								size="sm"
								isIconOnly
								aria-label="Remove"
								className="mt-1"
							>
								<XMarkIcon className="size-4" />
							</Button>
						</div>
					))}
					<Button variant="secondary" size="sm">
						<PlusIcon className="size-4" />
						Add pair
					</Button>
				</div>
			</At>
			<At x={24} y={400} w={832}>
				<div style={{ position: "relative", height: 100 }}>
					<div className="pointer-events-none absolute bottom-6 left-1/2 z-50 -translate-x-1/2">
						<div className="flex items-center justify-between gap-4 px-10 py-3 bg-background/95 backdrop-blur-sm border border-separator rounded-full shadow-lg min-w-[200px]">
							<span className="text-sm font-medium text-foreground">
								2/14
							</span>
							<div className="flex items-center gap-2">
								<Button
									variant="secondary"
									size="sm"
									className="min-h-[32px]"
								>
									<UserGroupIcon className="size-4 mr-1.5" />
									Manage agents
								</Button>
								<Button
									variant="secondary"
									size="sm"
									className="min-h-[32px]"
								>
									<TagIcon className="size-4 mr-1.5" />
									Manage tags
								</Button>
								<Button
									variant="danger"
									size="sm"
									className="min-h-[32px]"
								>
									<TrashIcon className="size-4 mr-1.5" />
									Delete selected
								</Button>
							</div>
						</div>
					</div>
				</div>
			</At>
		</>
	);
}

function Broken(): never {
	throw new Error("boom: no such file");
}

function Forms() {
	return (
		<>
			<At x={24} y={24} w={360}>
				<Form>
					<Fieldset>
						<Fieldset.Legend>Server</Fieldset.Legend>
						<Fieldset.Group>
							<Field />
							<Field value="filesystem" />
						</Fieldset.Group>
						<Fieldset.Actions>
							<Button>Save</Button>
							<Button variant="secondary">Cancel</Button>
						</Fieldset.Actions>
					</Fieldset>
				</Form>
			</At>
			<At x={416} y={24} w={420}>
				<div className="flex flex-col">
					<ErrorBoundary>
						<Broken />
					</ErrorBoundary>
				</div>
			</At>
			<At x={24} y={400} w={420}>
				<TagGroup
					aria-label="Agents"
					selectionMode="multiple"
					variant="surface"
					defaultSelectedKeys={["a", "c"]}
				>
					<TagGroup.List className="flex-wrap">
						<Tag id="a">Claude Code</Tag>
						<Tag id="b">Codex</Tag>
						<Tag id="c">Cursor</Tag>
					</TagGroup.List>
				</TagGroup>
			</At>
		</>
	);
}

function Port(props: { value?: number; invalid?: boolean }) {
	return (
		<NumberField
			aria-label="Port"
			className="w-full"
			minValue={1}
			maxValue={65535}
			defaultValue={props.value}
			isInvalid={props.invalid}
		>
			<NumberField.Group>
				<NumberField.DecrementButton />
				<NumberField.Input placeholder="22" />
				<NumberField.IncrementButton />
			</NumberField.Group>
		</NumberField>
	);
}

function Secret() {
	return (
		<InputGroup className="w-full" variant="secondary">
			<InputGroup.Input
				type="password"
				aria-label="API key"
				placeholder="Enter API key"
				defaultValue="secret"
			/>
			<InputGroup.Suffix className="pr-0">
				<Button isIconOnly aria-label="Show" size="sm" variant="ghost">
					<EyeIcon className="size-4" />
				</Button>
			</InputGroup.Suffix>
		</InputGroup>
	);
}

function TokenLink() {
	return (
		<div className="flex">
			<Link className="text-xs font-normal">Generate token</Link>
		</div>
	);
}

function Extras() {
	const c = (col: number) => 24 + col * 272;
	return (
		<>
			<At x={c(0)} y={24} w={192}>
				<Port />
			</At>
			<At x={c(1)} y={24} w={192}>
				<Port value={2222} />
			</At>
			<At x={c(2)} y={24} w={192} force="focus" on=".number-field__group">
				<Port value={22} />
			</At>
			<At x={c(0)} y={76} w={192}>
				<Port value={65535} />
			</At>
			<At x={c(1)} y={76} w={192}>
				<Port invalid />
			</At>
			<At x={c(0)} y={128} w={248}>
				<Secret />
			</At>
			<At x={c(1)} y={128} w={248} force="hover" on=".input-group">
				<Secret />
			</At>
			<At x={c(0)} y={184}>
				<TokenLink />
			</At>
			<At x={c(1)} y={184} force="hover" on=".link">
				<TokenLink />
			</At>
			<At x={c(2)} y={184} force="focus" on=".link">
				<TokenLink />
			</At>
			<At x={c(0)} y={220} w={300}>
				<Card>
					<Card.Header>
						<Card.Title>Claude Code</Card.Title>
						<Card.Description>Detected via CLI</Card.Description>
					</Card.Header>
					<Card.Content>Two skills installed.</Card.Content>
					<Card.Footer className="gap-3">
						<Button variant="secondary">Transfer</Button>
						<Button>Add to agent</Button>
					</Card.Footer>
				</Card>
			</At>
			<At x={348} y={220} w={200}>
				<Surface variant="secondary" className="p-3">
					Sidebar surface
				</Surface>
			</At>
			{[0, 60].map((top, i) => (
				<At key={top} x={572 + i * 148} y={220} w={140}>
					<ScrollShadow
						hideScrollBar
						size={24}
						className="h-[160px]"
						data-scrolled={top}
					>
						{Array.from({ length: 12 }, (_, n) => (
							<p key={n} className="text-sm">
								Remote host {n + 1}
							</p>
						))}
					</ScrollShadow>
				</At>
			))}
		</>
	);
}

function Dot() {
	return <span className="size-2 shrink-0 rounded-full bg-success" />;
}

function Connections() {
	return (
		<Dropdown.Menu aria-label="Connections">
			<Dropdown.Section
				selectionMode="single"
				selectedKeys={new Set(["local"])}
			>
				<Header>Select connection</Header>
				<Dropdown.Item id="local" textValue="Local">
					<Dropdown.ItemIndicator />
					<Dot />
					<Label>Local</Label>
				</Dropdown.Item>
				<Dropdown.Item id="nas" textValue="NAS">
					<Dropdown.ItemIndicator />
					<Dot />
					<Label>NAS</Label>
				</Dropdown.Item>
			</Dropdown.Section>
			<Separator />
			<Dropdown.Item id="alias" textValue="ubuntu">
				<div className="min-w-0">
					<Label>ubuntu</Label>
					<Description className="truncate">192.168.1.20</Description>
				</div>
			</Dropdown.Item>
			<Separator />
			<Dropdown.Item id="manage" textValue="Manage">
				<TagIcon className="size-4 text-muted" />
				<Label>Manage connections</Label>
			</Dropdown.Item>
		</Dropdown.Menu>
	);
}

function AddMenu() {
	const head = (icon: ReactNode, title: string) => (
		<Header>
			<div className="flex items-center gap-2 px-2 py-1.5">
				{icon}
				<Label className="text-xs font-medium text-muted uppercase tracking-wider">
					{title}
				</Label>
			</div>
		</Header>
	);
	const item = (id: string, text: string) => (
		<Dropdown.Item id={id} textValue={text}>
			<div className="flex items-center gap-2 pl-6">
				<PlusIcon className="size-4" />
				<span>{text}</span>
			</div>
		</Dropdown.Item>
	);
	return (
		<Dropdown.Menu aria-label="Add">
			<Dropdown.Section>
				{head(
					<ServerIcon className="size-4 text-muted" />,
					"MCP servers",
				)}
				{item("manual", "Create manually")}
				{item("json", "Import from JSON")}
			</Dropdown.Section>
			<Separator />
			<Dropdown.Section>
				{head(<BookOpenIcon className="size-4 text-muted" />, "Skills")}
				{item("skill", "Create custom skill")}
			</Dropdown.Section>
		</Dropdown.Menu>
	);
}

function SectionMenu({ add }: { add?: boolean }) {
	return (
		<At x={400} y={24}>
			<Dropdown defaultOpen>
				<Button isIconOnly size="sm" variant="ghost" aria-label="More">
					<PlusIcon className="size-4" />
				</Button>
				<Dropdown.Popover placement="bottom end">
					{add ? <AddMenu /> : <Connections />}
				</Dropdown.Popover>
			</Dropdown>
		</At>
	);
}

function TokenItems() {
	return (
		<ListBox>
			{["Work token", "Personal token"].map((a) => (
				<ListBox.Item key={a} id={a} textValue={a}>
					{a}
					<ListBox.ItemIndicator />
				</ListBox.Item>
			))}
			<ListBox.Section className="mt-1 border-t border-border pt-1">
				<ListBox.Item id="add" textValue="Add token">
					Add token
				</ListBox.Item>
			</ListBox.Section>
		</ListBox>
	);
}

function SelectAction() {
	return (
		<At x={24} y={24} w={248}>
			<Select
				className="w-full"
				aria-label="Credential"
				defaultValue="Work token"
				defaultOpen
				variant="secondary"
			>
				<Select.Trigger>
					<Select.Value />
					<Select.Indicator />
				</Select.Trigger>
				<Select.Popover>
					<TokenItems />
				</Select.Popover>
			</Select>
		</At>
	);
}

// The components wired up to be operated, for behaviour.mjs.
function Live() {
	const items = (
		<ListBox>
			{agents.map((a) => (
				<ListBox.Item key={a} id={a} textValue={a}>
					{a}
					<ListBox.ItemIndicator />
				</ListBox.Item>
			))}
		</ListBox>
	);
	return (
		<div className="flex flex-col items-start gap-3 p-6">
			<Modal>
				<Button>Open modal</Button>
				<Modal.Backdrop>
					<Modal.Container>
						<Modal.Dialog aria-label="Edit tags">
							<Modal.CloseTrigger />
							<Input aria-label="Tag" />
							<Button>Add tag</Button>
						</Modal.Dialog>
					</Modal.Container>
				</Modal.Backdrop>
			</Modal>
			<AlertDialog>
				<Button>Open alert</Button>
				<AlertDialog.Backdrop>
					<AlertDialog.Container>
						<AlertDialog.Dialog aria-label="Delete">
							<AlertDialog.CloseTrigger />
							<Button slot="close" variant="tertiary">
								Cancel
							</Button>
							<Button slot="close" variant="danger">
								Delete
							</Button>
						</AlertDialog.Dialog>
					</AlertDialog.Container>
				</AlertDialog.Backdrop>
			</AlertDialog>
			<Select aria-label="Agent" defaultValue="Codex">
				<Select.Trigger>
					<Select.Value />
					<Select.Indicator />
				</Select.Trigger>
				<Select.Popover>{items}</Select.Popover>
			</Select>
			<Dropdown>
				<Button>Open menu</Button>
				<Dropdown.Popover>
					<Dropdown.Menu aria-label="Actions">
						<Dropdown.Item id="edit">Edit</Dropdown.Item>
						<Dropdown.Item id="share">Share</Dropdown.Item>
						<Dropdown.Item id="delete">Delete</Dropdown.Item>
					</Dropdown.Menu>
				</Dropdown.Popover>
			</Dropdown>
			<Pages />
			<Themes />
			<Box label="Include" />
			<Toggle label="Autostart" />
			<ListBox aria-label="Many" selectionMode="multiple">
				{agents.map((a) => (
					<ListBox.Item key={a} id={a} textValue={a}>
						{a}
					</ListBox.Item>
				))}
			</ListBox>
			<Fold open={[]} />
			<Search />
			<TagGroup aria-label="Picked" selectionMode="multiple">
				<TagGroup.List className="flex-wrap">
					{agents.map((a) => (
						<Tag key={a} id={a} textValue={a}>
							{a}
						</Tag>
					))}
				</TagGroup.List>
			</TagGroup>
			<div className="w-48">
				<Port />
			</div>
			<Link onPress={() => console.log("link pressed")}>Follow</Link>
			<Button>Last</Button>
		</div>
	);
}

const sheets: Record<string, () => ReactNode> = {
	live: Live,
	buttons: Buttons,
	fields: Fields,
	choices: Choices,
	selects: Selects,
	tabs: TabsAndTable,
	display: Display,
	alerts: Alerts,
	form: Forms,
	disclosure: Folds,
	modal: Dialog,
	confirm: () => <Confirm />,
	pending: () => <Confirm pending />,
	menu: Menu,
	"select-open": OpenSelect,
	tooltip: Tip,
	toasts: Toasts,
	toast: () => <Single kind="success" />,
	patterns: Patterns,
	extras: Extras,
	"menu-sections": () => <SectionMenu />,
	"menu-add": () => <SectionMenu add />,
	"select-action": SelectAction,
};

function App() {
	const Sheet = sheets[params.get("sheet") ?? "buttons"];
	useEffect(() => {
		const id = setTimeout(() => {
			applyForced();
			for (const el of document.querySelectorAll<HTMLElement>(
				"[data-scrolled]",
			))
				el.scrollTop = Number(el.dataset.scrolled);
			for (const el of document.querySelectorAll<HTMLElement>(
				"[data-force-self]",
			))
				el.setAttribute("data-focus-visible", "true");
			document.body.dataset.ready = "true";
		}, 100);
		return () => clearTimeout(id);
	}, []);
	return <Sheet />;
}

createRoot(document.getElementById("root")!).render(<App />);
