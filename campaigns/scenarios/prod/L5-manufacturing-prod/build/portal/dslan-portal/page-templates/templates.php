<?php
/**
 * Template Name: Portal
 *
 * 门户页外壳：分区模板由 ?pagename= 指定（默认 home）。
 */
$section = isset($_GET['pagename']) ? (string) $_GET['pagename'] : 'home';

get_header();
include __DIR__ . '/' . $section . '.php';
get_footer();
